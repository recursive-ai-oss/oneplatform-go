//go:build linux

package wl

import "math"

// A size asked for in physical pixels becomes a surface size, in whole logical
// pixels, once the compositor says what the scale is.
//
// wp_fractional_scale_v1: a buffer is the surface size times the scale, rounded
// halfway away from zero, and surface sizes are integers. So some pixel sizes
// have no surface size (400 at 1.5: 266 gives 399, 267 gives 401); those get
// the next one up.
//
// Nothing obliges a compositor to send preferred_scale (or enter, which gives
// a whole-number scale) before the first frame is shown. A window that learns
// its scale only then is resized once.
func logicalFor(pixels int, scale float64) int {
	if pixels <= 0 {
		return 0
	}
	return max(int(math.Ceil((float64(pixels)-0.5)/scale)), 1)
}

// scaleKnown reports whether the scale is the compositor's word for this
// surface and not the initial 1 or a whole number standing in for a fraction.
func (w *Window) scaleKnown() bool {
	if w.fs != nil {
		return w.fracScale
	}
	return w.prefInt > 0 || len(w.entered) > 0
}

// pixelSizeWanted returns the logical size the asked-for pixel size comes to,
// 0 along an axis that was not asked for, while it is still to be applied.
func (w *Window) pixelSizeWanted() (width, height int, ok bool) {
	if w.pxW == 0 && w.pxH == 0 || !w.scaleKnown() {
		return 0, 0, false
	}
	return logicalFor(w.pxW, w.scale), logicalFor(w.pxH, w.scale), true
}

// pixelSizeDone forgets the asked-for pixel size once a frame has been shown
// at the right scale: from then on a change of scale keeps the logical size.
func (w *Window) pixelSizeDone() {
	if w.presented && w.scaleKnown() {
		w.pxW, w.pxH = 0, 0
	}
}

// fitPixelSize resizes a configured window when the scale arrives or changes
// while the pixel size is still to be applied.
func (w *Window) fitPixelSize() {
	nw, nh, ok := w.pixelSizeWanted()
	if !ok || !w.configured || w.closed {
		return
	}
	defer w.pixelSizeDone()
	if w.state.Maximized || w.state.Fullscreen || w.state.Tiled {
		return
	}
	if nw == 0 {
		nw = w.cw
	}
	if nh == 0 {
		nh = w.ch
	}
	if nw == w.cw && nh == w.ch {
		return
	}
	w.cw, w.ch = nw, nh
	switch {
	case w.top != nil:
		w.cfg.Width, w.cfg.Height = nw, nh
		w.normW, w.normH = nw, nh
		if w.csd {
			sw, sh := frameSize(nw, nh)
			w.xs.SetWindowGeometry(0, 0, int32(sw), int32(sh))
		}
		if !w.hidden {
			w.sendLimits() // a fixed size is a limit too
		}
	case w.layer != nil:
		w.requestLayerSize()
		w.surf.Commit()
	}
	w.emit(ResizeEvent{Width: nw, Height: nh})
}

// requestLayerSize asks for the layer surface's size again, leaving an axis
// that is stretched between two anchors at 0.
func (w *Window) requestLayerSize() {
	if w.pxW > 0 {
		w.layerW = w.cw
	}
	if w.pxH > 0 {
		w.layerH = w.ch
	}
	w.layer.SetSize(uint32(w.layerW), uint32(w.layerH))
}
