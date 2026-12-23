package shell

import (
	"context"
	"image/color"
	"runtime"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const colorPickerAvailable = true

func pickColor(_ context.Context, p ColorPicker) (color.NRGBA, error) {
	// The dialog runs a message loop on the calling thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	c := p.Initial
	rgb, ok, err := w32.ChooseColor(parentHWND(parentString(p.Parent)), uint32(c.R)|uint32(c.G)<<8|uint32(c.B)<<16)
	switch {
	case err != nil:
		return color.NRGBA{}, &UnavailableError{Service: "colour chooser", Err: err}
	case !ok:
		return color.NRGBA{}, ErrCanceled
	}
	return color.NRGBA{R: uint8(rgb), G: uint8(rgb >> 8), B: uint8(rgb >> 16), A: 255}, nil
}
