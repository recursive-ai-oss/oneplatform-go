package shell

import (
	"context"
	"image/color"
)

// The system pickers: the colour chooser of Windows and macOS. Where a system has none, the call returns a
// [*UnavailableError] and the program shows a popup of its own.

// ColorPicker describes a colour chooser.
type ColorPicker struct {
	// Title is the title of the macOS colour panel, "" for the system's. The
	// Windows dialog has its own.
	Title string
	// Initial is the colour selected when it opens. Alpha is ignored.
	Initial color.NRGBA
	// Parent is the window the chooser belongs to on Windows, nil taking
	// [WithParent]'s; elsewhere it is ignored.
	Parent Parent
	// Changed, when set, is called with each colour the person tries while the
	// macOS panel is open, on the main thread; it must not block. The other
	// systems only give the answer.
	Changed func(color.NRGBA)
}

// ColorPickerAvailable reports whether the system has a colour chooser:
// Windows and macOS do.
func ColorPickerAvailable() bool { return colorPickerAvailable }

// PickColor shows the system's colour chooser and blocks until the user is
// done. The result is opaque. It returns [ErrCanceled] when the user backs
// out; on macOS, whose colour panel has no OK button, closing it without a
// change is backing out.
//
// On macOS call it from the main thread, or while the main thread pumps the
// app's events. Ending ctx closes the panel on macOS; the Windows dialog stays
// until the user closes it.
func (d *Desktop) PickColor(ctx context.Context, p ColorPicker) (color.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return color.NRGBA{}, err
	}
	if _, ok := d.native.(*standDesktop); ok {
		return color.NRGBA{}, &UnavailableError{Service: "colour chooser", Requirement: "a desktop; this one is a stand-in"}
	}
	p.Parent = d.orDefault(p.Parent)
	return pickColor(ctx, p)
}
