package a11ytree

import (
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

// Two lines, the second read right to left.
func TestLineGeometry(t *testing.T) {
	n := a11y.Node{Text: "ab cd", Lines: []a11y.TextLine{
		{Start: 0, End: 3, Bounds: a11y.Rect{Width: 30, Height: 10}, Edges: []float64{0, 10, 20, 30}},
		{Start: 3, End: 5, Bounds: a11y.Rect{Y: 10, Width: 20, Height: 10}, Edges: []float64{20, 10, 0}},
	}}
	if got := LineStarts(&n); !slices.Equal(got, []int{3}) {
		t.Errorf("starts %v", got)
	}
	if got := RangeRects(&n, 1, 4); !slices.Equal(got, []a11y.Rect{{X: 10, Width: 20, Height: 10}, {X: 10, Y: 10, Width: 10, Height: 10}}) {
		t.Errorf("rects %v", got)
	}
	if a, b, c := OffsetAt(&n, 15, 5), OffsetAt(&n, 15, 15), OffsetAt(&n, 50, 5); a != 1 || b != 3 || c != -1 {
		t.Errorf("offsets %d %d %d", a, b, c)
	}
}

func TestCaretAt(t *testing.T) {
	n := &a11y.Node{Text: "ab cd", Lines: []a11y.TextLine{
		{Start: 0, End: 3, Bounds: a11y.Rect{Y: 0, Width: 30, Height: 20}, Edges: []float64{0, 10, 20, 30}},
		{Start: 3, End: 5, Bounds: a11y.Rect{Y: 20, Width: 20, Height: 20}, Edges: []float64{0, 10, 20}},
	}}
	for _, c := range []struct {
		x, y float64
		want int
	}{{-5, 5, 0}, {11, 5, 1}, {100, 5, 2}, {100, 30, 5}, {9, 25, 4}, {0, 500, 3}, {12, -9, 1}} {
		if got := CaretAt(n, c.x, c.y); got != c.want {
			t.Errorf("at %v,%v: %d, want %d", c.x, c.y, got, c.want)
		}
	}
	if got := CaretAt(&a11y.Node{Text: "ab"}, 1, 1); got != 0 {
		t.Errorf("without lines: %d", got)
	}
}
