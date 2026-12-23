package a11ytree

import "recursiveai.org/go/oneplatform/a11y"

// LineStarts are the offsets at which a node's laid-out lines begin, past the
// first; nil where the node does not say how its text is laid out, and lines
// then end at line feeds alone.
func LineStarts(n *a11y.Node) []int {
	var out []int
	for _, l := range n.Lines {
		if l.Start > 0 {
			out = append(out, l.Start)
		}
	}
	return out
}

// edged reports whether a line says where each of its characters is.
func edged(l *a11y.TextLine) bool { return l.End >= l.Start && len(l.Edges) == l.End-l.Start+1 }

// RangeRects are the rectangles of the characters from start to end, one a
// line. A node that does not say where its characters are answers none.
func RangeRects(n *a11y.Node, start, end int) []a11y.Rect {
	var out []a11y.Rect
	for i := range n.Lines {
		l := &n.Lines[i]
		a, b := max(start, l.Start), min(end, l.End)
		if a >= b {
			continue
		}
		r := l.Bounds
		if edged(l) {
			left, right := l.Edges[a-l.Start], l.Edges[a-l.Start]
			for _, x := range l.Edges[a-l.Start : b-l.Start+1] {
				left, right = min(left, x), max(right, x)
			}
			r.X, r.Width = left, right-left
		}
		out = append(out, r)
	}
	return out
}

// OffsetAt is the offset of the character at a point in window coordinates,
// -1 when no character is there.
func OffsetAt(n *a11y.Node, x, y float64) int {
	for i := range n.Lines {
		l := &n.Lines[i]
		if !l.Bounds.Contains(x, y) || !edged(l) {
			continue
		}
		for c := range l.End - l.Start {
			if a, b := l.Edges[c], l.Edges[c+1]; x >= min(a, b) && x < max(a, b) {
				return l.Start + c
			}
		}
	}
	return -1
}

// CaretAt is the caret position nearest a point in window coordinates: on the
// line at its height, or the closest one, and between the two characters the
// point is nearest to. It is 0 for a node that does not say where its text is.
func CaretAt(n *a11y.Node, x, y float64) int {
	var best *a11y.TextLine
	var off float64
	for i := range n.Lines {
		l := &n.Lines[i]
		d := max(l.Bounds.Y-y, y-(l.Bounds.Y+l.Bounds.Height), 0)
		if best == nil || d < off {
			best, off = l, d
		}
	}
	if best == nil {
		return 0
	}
	if !edged(best) {
		return best.Start
	}
	at, near := 0, -1.0
	for i, e := range best.Edges {
		if d := max(e-x, x-e); near < 0 || d < near {
			at, near = i, d
		}
	}
	// The end of a line that another follows is that line's start: stay before
	// the space or line feed the line ends with.
	if best.Start+at == best.End && at > 0 && best != &n.Lines[len(n.Lines)-1] {
		at--
	}
	return best.Start + at
}
