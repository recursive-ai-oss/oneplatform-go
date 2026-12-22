//go:build darwin && !ios && (amd64 || arm64)

package macscreen

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"recursiveai.org/go/oneplatform/internal/sysdesk"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const serviceName = "Screen capture"

// timeout bounds a capture whose caller set no deadline.
const timeout = 15 * time.Second

func load() error {
	if err := ns.Load(); err != nil {
		return &sysdesk.UnavailableError{Service: serviceName, Requirement: "the system frameworks"}
	}
	if err := ns.LoadFramework("ScreenCaptureKit"); err != nil {
		return &sysdesk.UnavailableError{Service: serviceName, Requirement: "the ScreenCaptureKit framework"}
	}
	return nil
}

// Display is one screen. The rectangle is in desktop points, origin at the
// top left of the primary display; Scale is pixels per point.
type Display struct {
	ID            uint32
	X, Y          int
	Width, Height int
	Scale         float64
	Primary       bool
	// Name is the screen's localized name, or "Display <ID>" when it has none.
	Name string
}

// maxDisplays bounds the display list.
const maxDisplays = 32

// Displays lists the active displays, primary first.
func Displays() ([]Display, error) {
	if err := load(); err != nil {
		return nil, err
	}
	ids := make([]byte, 4*maxDisplays)
	count := make([]byte, 4)
	var status uintptr
	ns.Buffer(ids, func(i uintptr) {
		ns.Buffer(count, func(n uintptr) {
			status = ns.Func("CGGetActiveDisplayList", []uintptr{maxDisplays, i, n})
		})
	})
	n := int(min(binary.LittleEndian.Uint32(count), maxDisplays))
	if uint32(status) != 0 || n == 0 {
		return nil, &sysdesk.UnavailableError{Service: serviceName, Requirement: "a display"}
	}
	main := uint32(ns.Func("CGMainDisplayID", nil))
	names := screenNames()
	var out []Display
	for k := range n {
		id := binary.LittleEndian.Uint32(ids[4*k:])
		r := ns.FuncGetRect("CGDisplayBounds", []uintptr{uintptr(id)})
		d := Display{ID: id, X: int(r.X), Y: int(r.Y), Width: int(r.W), Height: int(r.H), Scale: 1, Primary: id == main, Name: names[id]}
		if d.Name == "" {
			d.Name = fmt.Sprintf("Display %d", id)
		}
		if mode := ns.Func("CGDisplayCopyDisplayMode", []uintptr{uintptr(id)}); mode != 0 {
			if px := ns.Func("CGDisplayModeGetPixelWidth", []uintptr{mode}); px > 0 && d.Width > 0 {
				d.Scale = float64(px) / float64(d.Width)
			}
			ns.Func("CGDisplayModeRelease", []uintptr{mode})
		}
		if d.Primary {
			out = append([]Display{d}, out...)
		} else {
			out = append(out, d)
		}
	}
	return out, nil
}

// screenNames maps display IDs to NSScreen localizedName; the
// NSScreenNumber entry of a screen's device description is its display ID.
func screenNames() map[uint32]string {
	names := map[uint32]string{}
	ns.Pool(func() {
		list := ns.Send(ns.Class("NSScreen"), "screens")
		for i := range min(ns.Send(list, "count"), maxDisplays) {
			screen := ns.Send(list, "objectAtIndex:", i)
			number := ns.Send(ns.Send(screen, "deviceDescription"), "objectForKey:", ns.String("NSScreenNumber"))
			if name, err := ns.GoString(ns.Send(screen, "localizedName"), 1024); err == nil && number != 0 {
				names[uint32(ns.Send(number, "unsignedIntValue"))] = name
			}
		}
	})
	return names
}

// Allowed reports the Screen Recording permission, without asking for it.
func Allowed() bool {
	return ns.Load() == nil && ns.Func("CGPreflightScreenCaptureAccess", nil)&0xff != 0
}

// Capture returns the pixels of a rectangle of the desktop (points), 4 bytes
// each, blue first, alpha 255, at the display's pixel density.
func Capture(ctx context.Context, x, y, width, height int) (w, h int, pix []byte, err error) {
	if err = load(); err != nil {
		return
	}
	// Without the permission the system hands out the wallpaper alone, which
	// would pass for a capture.
	if !Allowed() {
		err = &sysdesk.PermissionError{Permission: "Screen Recording", Detail: "allow the program in System Settings, Privacy & Security, Screen & System Audio Recording"}
		return
	}
	if width <= 0 || height <= 0 || width > 1<<15 || height > 1<<15 {
		err = errors.New("macscreen: empty or oversized rectangle")
		return
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	ns.Pool(func() {
		manager := ns.Class("SCScreenshotManager")
		if manager == 0 || !ns.Bool(manager, "respondsToSelector:", ns.Sel("captureImageInRect:completionHandler:")) {
			err = &sysdesk.UnavailableError{Service: serviceName, Requirement: "macOS 15.2 or later"}
			return
		}
		var done ns.Capture
		if done, err = ns.NewCapture(false); err != nil {
			return
		}
		ns.SendRect(manager, "captureImageInRect:completionHandler:",
			ns.Rect{X: float64(x), Y: float64(y), W: float64(width), H: float64(height)}, done.Block())
		image, failure, werr := done.Wait(ctx, nil)
		if werr != nil {
			err = werr
			return
		}
		if failure != 0 {
			defer ns.Release(failure)
		}
		if image == 0 {
			msg, _ := ns.GoString(ns.Send(failure, "localizedDescription"), 1024)
			err = &sysdesk.UnavailableError{Service: serviceName, Requirement: "the system to capture: " + msg}
			return
		}
		defer ns.Release(image)
		w, h, pix, err = ns.ImagePixels(image)
		for i := 3; i < len(pix); i += 4 {
			pix[i] = 255
		}
	})
	return
}
