//go:build linux

package wl

import "math"

// Client-side frame. A compositor that offers no server-side decorations
// (weston's desktop shell, or any compositor without xdg-decoration) expects
// the client to draw a title bar and borders; xdg-decoration says "the
// client draws them" with mode client_side. The frame is part of the
// window's surface, so the application sees only the content rectangle
// inside it.
const (
	csdBorder  = 1  // logical pixels left, right and bottom
	csdTitle   = 32 // logical pixels of title bar above the content
	csdButton  = 28 // width of a title-bar button
	csdGrip    = 5  // width of the resize band inside the outer edge
	csdCorner  = 12 // length of a corner's resize band
	csdPadIcon = 9
)

// hit names what is under a point of a client-side-framed window.
type hit uint8

const (
	hitNone hit = iota
	hitContent
	hitTitle
	hitClose
	hitMaximize
	hitMinimize
	hitEdge // with the edge in hitInfo.edge
)

// frameSize converts a content size to the surface size including the frame,
// in logical pixels.
func frameSize(cw, ch int) (int, int) { return cw + 2*csdBorder, ch + csdTitle + csdBorder }

// contentSize is the inverse of frameSize.
func contentSize(sw, sh int) (int, int) {
	w, h := sw-2*csdBorder, sh-csdTitle-csdBorder
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h
}

// hitTest classifies a point in surface-logical coordinates. sw and sh are
// the surface size, maxed disables the resize bands.
func hitTest(x, y float64, sw, sh int, maxed bool) (hit, uint32) {
	if x < 0 || y < 0 || x >= float64(sw) || y >= float64(sh) {
		return hitNone, 0
	}
	if !maxed {
		var e uint32
		switch {
		case x < csdGrip:
			e |= 4 // left
		case x >= float64(sw-csdGrip):
			e |= 8 // right
		}
		switch {
		case y < csdGrip:
			e |= 1 // top
		case y >= float64(sh-csdGrip):
			e |= 2 // bottom
		}
		// Corners are longer than the straight bands.
		if e&(4|8) != 0 && e&(1|2) == 0 {
			if y < csdCorner {
				e |= 1
			} else if y >= float64(sh-csdCorner) {
				e |= 2
			}
		}
		if e&(1|2) != 0 && e&(4|8) == 0 {
			if x < csdCorner {
				e |= 4
			} else if x >= float64(sw-csdCorner) {
				e |= 8
			}
		}
		if e != 0 {
			return hitEdge, e
		}
	}
	if y < csdTitle {
		bx := float64(sw - csdBorder)
		switch {
		case x >= bx-csdButton:
			return hitClose, 0
		case x >= bx-2*csdButton:
			return hitMaximize, 0
		case x >= bx-3*csdButton:
			return hitMinimize, 0
		}
		return hitTitle, 0
	}
	return hitContent, 0
}

type rgba [4]uint8 // B, G, R, A as stored in ARGB8888 little endian

var (
	frameActive   = rgba{0xf4, 0xf2, 0xf2, 0xff}
	frameInactive = rgba{0xe4, 0xe4, 0xe4, 0xff}
	frameBorder   = rgba{0x9a, 0x9a, 0x9a, 0xff}
	frameGlyph    = rgba{0x30, 0x30, 0x30, 0xff}
	frameClose    = rgba{0x4a, 0x4a, 0xd8, 0xff}
)

// drawFrame paints the title bar, border and buttons into a surface-sized
// buffer of pw x ph pixels at the given scale. The content rectangle is left
// untouched: the caller copies the application's pixels into it.
func drawFrame(pix []byte, stride, pw, ph int, scale float64, active, maxed bool, closeHot bool, title string) {
	px := func(v int) int { return int(math.Round(float64(v) * scale)) }
	tb, bd := px(csdTitle), px(csdBorder)
	if bd < 1 {
		bd = 1
	}
	bg := frameActive
	if !active {
		bg = frameInactive
	}
	fill := func(x0, y0, x1, y1 int, c rgba) {
		x0, y0 = max(x0, 0), max(y0, 0)
		x1, y1 = min(x1, pw), min(y1, ph)
		for y := y0; y < y1; y++ {
			row := pix[y*stride:]
			for x := x0; x < x1; x++ {
				copy(row[x*4:x*4+4], c[:])
			}
		}
	}
	fill(0, 0, pw, tb, bg)
	fill(0, tb, bd, ph, frameBorder)
	fill(pw-bd, tb, pw, ph, frameBorder)
	fill(0, ph-bd, pw, ph, frameBorder)
	fill(0, 0, pw, bd, frameBorder)
	fill(0, tb-1, pw, tb, frameBorder)

	// Buttons right to left: close, maximise, minimise. Glyphs are drawn
	// from rectangles so no font or image is needed.
	bw := px(csdButton)
	g := px(csdPadIcon)
	line := max(px(1), 1)
	cx := pw - bd - bw/2
	cy := tb / 2
	if closeHot {
		fill(pw-bd-bw, bd, pw-bd, tb-1, frameClose)
	}
	// close: a cross of two diagonals
	for i := -g / 2; i <= g/2; i++ {
		fill(cx+i, cy+i, cx+i+line, cy+i+line, frameGlyph)
		fill(cx+i, cy-i, cx+i+line, cy-i+line, frameGlyph)
	}
	cx -= bw
	if maxed { // restore: two offset squares
		o := max(g/4, 2)
		box(fill, cx-g/2+o, cy-g/2, cx+g/2, cy+g/2-o, line)
		box(fill, cx-g/2, cy-g/2+o, cx+g/2-o, cy+g/2, line)
	} else {
		box(fill, cx-g/2, cy-g/2, cx+g/2, cy+g/2, line)
	}
	cx -= bw
	fill(cx-g/2, cy+g/2-line, cx+g/2, cy+g/2, frameGlyph)

	// Title: left of the buttons, a dot size that grows with the scale.
	drawTitle(fill, title, px(10), cx-bw/2, tb, max(int(math.Round(scale)), 1), frameGlyph)
}

func box(fill func(x0, y0, x1, y1 int, c rgba), x0, y0, x1, y1, t int) {
	fill(x0, y0, x1, y0+t, frameGlyph)
	fill(x0, y1-t, x1, y1, frameGlyph)
	fill(x0, y0, x0+t, y1, frameGlyph)
	fill(x1-t, y0, x1, y1, frameGlyph)
}
