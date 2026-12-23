//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"image/color"
	"math"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const colorPickerAvailable = true

// colorStep reports the panel's colour to the open chooser. Main thread only,
// like the shared panel.
var colorStep func()

func pickColor(ctx context.Context, p ColorPicker) (color.NRGBA, error) {
	var (
		out     color.NRGBA
		failure error
	)
	err := macwin.OnMain(ctx, func() { out, failure = runColorPanel(ctx, p.Title, p.Initial, p.Changed) })
	if err != nil {
		return color.NRGBA{}, err
	}
	return out, failure
}

// runColorPanel runs the shared colour panel as a modal window: closing it is
// the answer.
func runColorPanel(ctx context.Context, title string, initial color.NRGBA, changed func(color.NRGBA)) (color.NRGBA, error) {
	unavailable := &UnavailableError{Service: "colour chooser", Requirement: "a macOS session with a window server"}
	if _, err := ns.NewClass("OnePlatformColorPanelDelegate", "NSObject", nil, []ns.Method{
		{Sel: "colorChanged:", Types: "v@:@", Do: func(*ns.Call) {
			if colorStep != nil {
				colorStep()
			}
		}},
		{Sel: "windowWillClose:", Types: "v@:@", Do: func(*ns.Call) {
			ns.Send(sharedApp(), "stopModal")
		}},
	}); err != nil {
		unavailable.Err = err
		return color.NRGBA{}, unavailable
	}
	panel := ns.ID(ns.Send(ns.Class("NSColorPanel"), "sharedColorPanel"))
	delegate := ns.New("OnePlatformColorPanelDelegate")
	if panel == 0 || delegate == 0 {
		return color.NRGBA{}, unavailable
	}
	defer ns.Release(delegate)
	srgb := ns.Send(ns.Class("NSColorSpace"), "sRGBColorSpace")
	values := func() color.NRGBA {
		c := ns.ID(ns.Send(ns.ID(ns.Send(panel, "color")), "colorUsingColorSpace:", srgb))
		byteOf := func(sel string) uint8 { return uint8(math.Round(min(max(ns.Float(c, sel), 0), 1) * 255)) }
		return color.NRGBA{R: byteOf("redComponent"), G: byteOf("greenComponent"), B: byteOf("blueComponent"), A: 255}
	}
	// The panel is shared, so its own title is put back.
	if title != "" {
		previous := ns.Retain(ns.ID(ns.Send(panel, "title")))
		ns.Send(panel, "setTitle:", ns.String(title))
		defer func() {
			ns.Send(panel, "setTitle:", previous)
			ns.Release(previous)
		}()
	}
	ns.Send(panel, "setShowsAlpha:", 0)
	ns.Send(panel, "setColor:", ns.SendF(ns.Class("NSColor"), "colorWithSRGBRed:green:blue:alpha:", nil,
		float64(initial.R)/255, float64(initial.G)/255, float64(initial.B)/255, 1))
	before := values()
	if changed != nil {
		// Continuous: each step of a drag in the panel sends the action.
		last := before
		colorStep = func() {
			if c := values(); c != last {
				last = c
				changed(c)
			}
		}
		ns.Send(panel, "setContinuous:", 1)
		ns.Send(panel, "setTarget:", uintptr(delegate))
		ns.Send(panel, "setAction:", ns.Sel("colorChanged:"))
		defer func() {
			ns.Send(panel, "setTarget:", 0)
			ns.Send(panel, "setAction:", 0)
			colorStep = nil
		}()
	}
	ns.Send(panel, "setDelegate:", uintptr(delegate))
	defer ns.Send(panel, "setDelegate:", 0)
	stop := context.AfterFunc(ctx, func() {
		c, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		_ = macwin.OnMain(c, func() {
			if ns.Bool(panel, "isVisible") {
				ns.Send(panel, "close")
			}
		})
	})
	defer stop()
	awake := macwin.KeepModalAwake()
	ns.Send(sharedApp(), "runModalForWindow:", uintptr(panel))
	awake()
	if ctx.Err() != nil {
		ns.Send(panel, "close")
		return color.NRGBA{}, ctx.Err()
	}
	if after := values(); after != before {
		return after, nil
	}
	return color.NRGBA{}, ErrCanceled
}

func sharedApp() ns.ID { return ns.ID(ns.Send(ns.Class("NSApplication"), "sharedApplication")) }
