//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"errors"
	"fmt"
	"math"

	"recursiveai.org/go/oneplatform/internal/backend"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// maxFrameDim bounds the sides of a presented picture in pixels.
const maxFrameDim = 16384

// Present shows a picture in a layer above the window's Metal layer, its top
// left pixel at the top left of the content and one image pixel per screen
// pixel. The whole picture is replaced; damage rectangles are not needed. The
// picture is opaque.
func (w *win) Present(f backend.Frame) error {
	if w.closed || !ns.IsMainThread() {
		return backend.ErrClosed
	}
	if f.Width <= 0 || f.Height <= 0 || f.Width > maxFrameDim || f.Height > maxFrameDim {
		return fmt.Errorf("oneplatform: invalid frame size %d x %d", f.Width, f.Height)
	}
	stride := f.Stride
	if stride == 0 {
		stride = f.Width * 4
	}
	if f.Damage != nil && len(f.Damage) == 0 {
		return nil // nothing changed
	}
	var err error
	ns.Pool(func() {
		var img uintptr
		img, err = ns.NewImage(f.Pix, f.Width, f.Height, stride, w.spec.Transparent)
		if err != nil {
			err = errors.New("oneplatform: the pixel buffer does not hold the frame")
			return
		}
		defer ns.CFRelease(img)
		tx := ns.Class("CATransaction")
		ns.Send(tx, "begin")
		ns.Send(tx, "setDisableActions:", 1)
		if w.pixels == 0 {
			w.pixels = ns.New("CALayer")
			// kCALayerMinYMargin keeps the layer at the top when the view grows.
			ns.Send(w.pixels, "setAutoresizingMask:", 1<<3)
			ns.Send(w.layer, "addSublayer:", w.pixels)
		}
		w.pixelSize = ns.Size{W: float64(f.Width), H: float64(f.Height)}
		w.placePixels(ns.GetRect(w.view, "bounds"))
		ns.Send(w.pixels, "setContents:", img)
		ns.Send(tx, "commit")
		ns.Send(tx, "flush")
		if w.spec.Transparent {
			ns.Send(w.win, "invalidateShadow") // it follows the picture's alpha
		}
	})
	return err
}

// placePixels anchors the picture at the top left of a view of bounds c.
func (w *win) placePixels(c ns.Rect) {
	if w.pixels == 0 || w.scale <= 0 {
		return
	}
	width, height := w.pixelSize.W/w.scale, w.pixelSize.H/w.scale
	ns.SendF(w.pixels, "setContentsScale:", nil, w.scale)
	ns.SendRect(w.pixels, "setFrame:", ns.Rect{Y: math.Round(c.H - height), W: width, H: height})
}
