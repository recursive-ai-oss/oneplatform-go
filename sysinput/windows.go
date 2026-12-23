//go:build windows

package sysinput

import (
	"context"
	"fmt"
	"recursiveai.org/go/oneplatform/event"
	"unicode/utf16"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/keys"
)

// winInput sends events through SendInput
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-sendinput).
// A locked desktop or a UAC prompt on the secure desktop swallows the events;
// SendInput then reports fewer events than were given, which is an error here.
type winInput struct{}

func openWindows(context.Context, config) (backend, error) { return winInput{}, nil }

func (winInput) name() Backend { return Windows }
func (winInput) close() error  { return nil }

func send(in ...w32.Input) error {
	if n := w32.SendInput(in); n != len(in) {
		return &PermissionError{Permission: "Input on the desktop",
			Detail: "SendInput was blocked: use an unlocked interactive desktop that no elevated window holds"}
	}
	return nil
}

// virtualScreen is the desktop rectangle every monitor spans.
func virtualScreen() (x, y, w, h int) {
	return w32.GetSystemMetrics(76), w32.GetSystemMetrics(77), w32.GetSystemMetrics(78), w32.GetSystemMetrics(79)
}

func (winInput) moveTo(_ context.Context, x, y int) error {
	vx, vy, vw, vh := virtualScreen()
	if vw <= 0 || vh <= 0 {
		return unavailableX("a desktop with a display")
	}
	// Absolute coordinates are 0 to 65535 over the virtual desktop; rounding up
	// lands on the pixel asked for (see MOUSEINPUT, dx).
	nx := ((x-vx)*65536 + vw - 1) / vw
	ny := ((y-vy)*65536 + vh - 1) / vh
	return send(w32.MouseInput(int32(nx), int32(ny), 0, w32.MOUSEEVENTF_MOVE|w32.MOUSEEVENTF_ABSOLUTE|w32.MOUSEEVENTF_VIRTUALDESK))
}

func (b winInput) moveBy(ctx context.Context, dx, dy int) error {
	// A relative SendInput move goes through pointer acceleration; an absolute
	// move from the current position lands exactly.
	p := w32.GetCursorPos()
	return b.moveTo(ctx, int(p.X)+dx, int(p.Y)+dy)
}

func (winInput) button(_ context.Context, b event.Button, down bool) error {
	var flags, data uint32
	switch b {
	case event.ButtonLeft:
		flags = w32.MOUSEEVENTF_LEFTDOWN
		if !down {
			flags = w32.MOUSEEVENTF_LEFTUP
		}
	case event.ButtonRight:
		flags = w32.MOUSEEVENTF_RIGHTDOWN
		if !down {
			flags = w32.MOUSEEVENTF_RIGHTUP
		}
	case event.ButtonMiddle:
		flags = w32.MOUSEEVENTF_MIDDLEDOWN
		if !down {
			flags = w32.MOUSEEVENTF_MIDDLEUP
		}
	case event.ButtonBack, event.ButtonForward:
		flags = w32.MOUSEEVENTF_XDOWN
		if !down {
			flags = w32.MOUSEEVENTF_XUP
		}
		data = 1 // XBUTTON1
		if b == event.ButtonForward {
			data = 2 // XBUTTON2
		}
	default:
		return fmt.Errorf("%w: mouse button %d", ErrInvalid, b)
	}
	return send(w32.MouseInput(0, 0, data, flags))
}

// scroll sends whole wheel notches: WHEEL_DELTA (120) each. Down and right are
// positive for the caller; the system's wheel reports away from the user as
// positive, so vertical is negated.
func (winInput) scroll(_ context.Context, dx, dy int) error {
	if dy != 0 {
		if err := send(w32.MouseInput(0, 0, uint32(int32(-dy*120)), w32.MOUSEEVENTF_WHEEL)); err != nil {
			return err
		}
	}
	if dx != 0 {
		return send(w32.MouseInput(0, 0, uint32(int32(dx*120)), w32.MOUSEEVENTF_HWHEEL))
	}
	return nil
}

func (winInput) key(_ context.Context, k keys.Key, down bool) error {
	scan, ext, ok := k.WindowsScan()
	if !ok {
		return fmt.Errorf("%w: key %v has no Windows scan code", ErrInvalid, k)
	}
	flags := uint32(w32.KEYEVENTF_SCANCODE)
	if ext {
		flags |= w32.KEYEVENTF_EXTENDEDKEY
	}
	if !down {
		flags |= w32.KEYEVENTF_KEYUP
	}
	return send(w32.KeyInput(0, uint16(scan), flags))
}

// typeText sends each UTF-16 unit as a KEYEVENTF_UNICODE packet, which any
// layout accepts; the target sees WM_CHAR, as the package documents.
func (winInput) typeText(_ context.Context, text string) error {
	var in []w32.Input
	for _, r := range text {
		switch r {
		case '\n':
			in = append(in, w32.KeyInput(0x0D, 0, 0), w32.KeyInput(0x0D, 0, w32.KEYEVENTF_KEYUP))
			continue
		case '\t':
			in = append(in, w32.KeyInput(0x09, 0, 0), w32.KeyInput(0x09, 0, w32.KEYEVENTF_KEYUP))
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			in = append(in, w32.KeyInput(0, u, w32.KEYEVENTF_UNICODE), w32.KeyInput(0, u, w32.KEYEVENTF_UNICODE|w32.KEYEVENTF_KEYUP))
		}
	}
	return send(in...)
}
