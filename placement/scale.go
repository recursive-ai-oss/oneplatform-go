package placement

import "math"

// Scale is a display's ratio of physical pixels to logical units: 1 is
// 96 dpi, 1.5 is 144 dpi, 2 is a typical high-density panel.
// The zero value and any non-finite or non-positive value count as 1.
type Scale float64

func (s Scale) factor() float64 {
	f := float64(s)
	if f > 0 && !math.IsInf(f, 0) && !math.IsNaN(f) {
		return f
	}
	return 1
}

// Physical converts a logical length to physical pixels, rounding half away
// from zero.
func (s Scale) Physical(v int) int { return int(math.Round(float64(v) * s.factor())) }

// Logical converts physical pixels to a logical length, rounding half away
// from zero.
func (s Scale) Logical(v int) int { return int(math.Round(float64(v) / s.factor())) }

// PhysicalRect converts a logical rectangle to physical pixels. The edges are
// scaled and rounded, not the origin and size, so rectangles that touch
// in logical units still touch afterwards.
func (s Scale) PhysicalRect(r Rect) Rect {
	x0, y0 := s.Physical(r.X), s.Physical(r.Y)
	return Rect{x0, y0, s.Physical(r.Right()) - x0, s.Physical(r.Bottom()) - y0}
}

// LogicalRect is PhysicalRect's inverse, with the same edge rounding.
func (s Scale) LogicalRect(r Rect) Rect {
	x0, y0 := s.Logical(r.X), s.Logical(r.Y)
	return Rect{x0, y0, s.Logical(r.Right()) - x0, s.Logical(r.Bottom()) - y0}
}

// Screen is one screen of a multi-display layout, for placing windows.
type Screen struct {
	// Bounds is the screen's work area in the shared desktop space.
	Bounds Rect
	// Scale is the display's scale factor.
	Scale Scale
}

// ScreenAt returns the index of the screen that holds p, or the nearest one
// (the earlier on a tie) when p is outside all of them; -1 for no screens.
func ScreenAt(screens []Screen, p Point) int {
	best, bestDist := -1, 0
	for i, d := range screens {
		b := d.Bounds
		dx := max(b.X-p.X, p.X-(b.Right()-1), 0)
		dy := max(b.Y-p.Y, p.Y-(b.Bottom()-1), 0)
		if dist := dx*dx + dy*dy; best < 0 || dist < bestDist {
			best, bestDist = i, dist
		}
	}
	return best
}
