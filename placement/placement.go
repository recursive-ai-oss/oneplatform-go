// Package placement holds the arithmetic for placing popups, menus and
// windows: anchors, gravity and constraint adjustment as the xdg_positioner
// interface of xdg-shell defines them, stored window placements that survive
// a changed monitor layout, and scale conversion between logical and physical
// pixels.
//
// Everything here is pure data in, pure data out. Coordinates are integers in
// one coordinate space chosen by the caller (the parent surface's for popups,
// the desktop's for windows); y grows downwards.
package placement

import (
	"fmt"
	"strings"
)

// Point is a position. X grows to the right and Y downwards.
type Point struct{ X, Y int }

// Size is a width and height. A size with a non-positive side has no area.
// Width and Height are in the same units as positions.
type Size struct{ Width, Height int }

// Rect is a rectangle: the top-left corner and the size.
type Rect struct{ X, Y, Width, Height int }

// Right returns the x coordinate just past the rectangle's right edge.
func (r Rect) Right() int { return r.X + r.Width }

// Bottom returns the y coordinate just past the rectangle's bottom edge.
func (r Rect) Bottom() int { return r.Y + r.Height }

// Empty reports whether the rectangle has no area.
func (r Rect) Empty() bool { return r.Width <= 0 || r.Height <= 0 }

// Intersect returns the overlap of r and o; it is empty when they do not
// overlap.
func (r Rect) Intersect(o Rect) Rect {
	x0, y0 := max(r.X, o.X), max(r.Y, o.Y)
	x1, y1 := min(r.Right(), o.Right()), min(r.Bottom(), o.Bottom())
	if x1 <= x0 || y1 <= y0 {
		return Rect{}
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Edge names a point on a rectangle: its edges' midpoints, its corners, or
// its centre. For a popup it is both the anchor (where on the anchor
// rectangle the popup attaches) and the gravity (the direction the popup
// extends from that point).
type Edge uint8

// The edges. None is the centre of the rectangle, and as gravity it centres
// the popup on the anchor point.
const (
	None Edge = iota
	Top
	Bottom
	Left
	Right
	TopLeft
	BottomLeft
	TopRight
	BottomRight
	// Center is the middle. It says so where None, the zero value, would mean
	// the default.
	Center
)

var edgeNames = [...]string{"none", "top", "bottom", "left", "right", "top_left", "bottom_left", "top_right", "bottom_right", "center"}

// String returns the edge's name as the protocol spells it: "top_left".
func (e Edge) String() string {
	if int(e) < len(edgeNames) {
		return edgeNames[e]
	}
	return fmt.Sprintf("Edge(%d)", uint8(e))
}

// ParseEdge reads an edge by its String name.
func ParseEdge(s string) (Edge, error) {
	for i, n := range edgeNames {
		if n == s {
			return Edge(i), nil
		}
	}
	return None, fmt.Errorf("placement: unknown edge %q", s)
}

// axes returns the edge's horizontal and vertical component: -1 for the
// left/top side, +1 for the right/bottom side, 0 for the middle.
func (e Edge) axes() (x, y int) {
	switch e {
	case Top:
		return 0, -1
	case Bottom:
		return 0, 1
	case Left:
		return -1, 0
	case Right:
		return 1, 0
	case TopLeft:
		return -1, -1
	case BottomLeft:
		return -1, 1
	case TopRight:
		return 1, -1
	case BottomRight:
		return 1, 1
	}
	return 0, 0
}

// Adjust is a set of constraint adjustments, applied per axis in the order
// flip, slide, resize when the popup does not fit its constraint rectangle.
type Adjust uint8

// The adjustments, as xdg_positioner's constraint_adjustment names them.
const (
	// SlideX moves the popup along x until it fits.
	SlideX Adjust = 1 << iota
	// SlideY moves the popup along y until it fits.
	SlideY
	// FlipX mirrors anchor and gravity horizontally when that makes the popup fit.
	FlipX
	// FlipY mirrors anchor and gravity vertically when that makes the popup fit.
	FlipY
	// ResizeX narrows the popup to the part that fits.
	ResizeX
	// ResizeY shortens the popup to the part that fits.
	ResizeY
)

var adjustNames = [...]string{"slide_x", "slide_y", "flip_x", "flip_y", "resize_x", "resize_y"}

// ParseAdjust reads one adjustment by name ("flip_x").
func ParseAdjust(s string) (Adjust, error) {
	for i, n := range adjustNames {
		if n == s {
			return 1 << i, nil
		}
	}
	return 0, fmt.Errorf("placement: unknown adjustment %q", s)
}

// String lists the set's names joined by "|"; the empty set is "none".
func (a Adjust) String() string {
	var parts []string
	for i, n := range adjustNames {
		if a&(1<<i) != 0 {
			parts = append(parts, n)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

// Popup describes a popup or menu to place next to an anchor rectangle.
// The zero value anchors at the centre of an empty rectangle at the origin;
// Below builds the usual drop-down.
type Popup struct {
	// AnchorRect is the rectangle the popup attaches to, in the parent's
	// coordinates.
	AnchorRect Rect
	// Size is the popup's requested size.
	Size Size
	// Anchor is the point of AnchorRect the popup attaches to.
	Anchor Edge
	// Gravity is the direction the popup extends from the anchor point.
	Gravity Edge
	// Offset is added to the popup's position after anchor and gravity, in
	// the parent's coordinates. A flip keeps this offset unchanged.
	Offset Point
	// Adjust says what may change when the popup leaves Constraint.
	Adjust Adjust
	// Constraint is the area the popup must stay in (the work area in the
	// parent's coordinates); nil means unconstrained and nothing adjusts.
	Constraint *Rect
}

// Below returns the default placement: the popup just below anchor, left edges
// aligned (anchor bottom-left, gravity bottom-right).
func Below(anchor Rect, size Size) Popup {
	return Popup{AnchorRect: anchor, Size: size, Anchor: BottomLeft, Gravity: BottomRight}
}

// Solve places the popup and returns its rectangle in the parent's
// coordinates. Both axes are independent, so each is solved on its own.
//
// xdg-shell, xdg_positioner.set_constraint_adjustment: a flip is kept only
// if the flipped popup is no longer constrained; a slide then moves the
// popup the least that makes it fit; a resize cuts off the part outside.
func (p Popup) Solve() Rect {
	ax, ay := p.Anchor.axes()
	gx, gy := p.Gravity.axes()
	var cx0, cx1, cy0, cy1 int
	var cons bool
	if p.Constraint != nil {
		cons = true
		cx0, cx1 = p.Constraint.X, p.Constraint.Right()
		cy0, cy1 = p.Constraint.Y, p.Constraint.Bottom()
	}
	x, w := solveAxis(p.AnchorRect.X, p.AnchorRect.Width, p.Size.Width, ax, gx, p.Offset.X,
		cons, cx0, cx1, p.Adjust&FlipX != 0, p.Adjust&SlideX != 0, p.Adjust&ResizeX != 0)
	y, h := solveAxis(p.AnchorRect.Y, p.AnchorRect.Height, p.Size.Height, ay, gy, p.Offset.Y,
		cons, cy0, cy1, p.Adjust&FlipY != 0, p.Adjust&SlideY != 0, p.Adjust&ResizeY != 0)
	return Rect{x, y, w, h}
}

// axisPos is the popup's start along one axis: the anchor point (a is -1,
// 0 or +1 for start, middle, end), moved by the gravity (g: -1 puts the
// popup before the point, +1 after, 0 centred on it) and the offset.
// Odd lengths round down: the protocol does not say how a centred axis rounds.
func axisPos(start, length, size, a, g, off int) int {
	pt := start
	switch a {
	case 0:
		pt += floorDiv(length, 2)
	case 1:
		pt += length
	}
	switch g {
	case -1:
		pt -= size
	case 0:
		pt -= floorDiv(size, 2)
	}
	return pt + off
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func solveAxis(start, length, size, a, g, off int, cons bool, c0, c1 int, flip, slide, resize bool) (pos, outSize int) {
	pos, outSize = axisPos(start, length, size, a, g, off), size
	if !cons {
		return
	}
	out := func(p int) bool { return p < c0 || p+outSize > c1 }
	if !out(pos) {
		return
	}
	if flip {
		if q := axisPos(start, length, size, -a, -g, off); !out(q) {
			return q, outSize
		}
	}
	if slide && out(pos) {
		if pos+outSize > c1 {
			pos = c1 - outSize
		}
		if pos < c0 {
			pos = c0
		}
	}
	if resize && out(pos) {
		lo, hi := max(pos, c0), min(pos+outSize, c1)
		if hi > lo {
			pos, outSize = lo, hi-lo
		}
	}
	return
}
