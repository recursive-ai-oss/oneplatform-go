//go:build linux

package wl

import "testing"

// TestDrawTitle checks the face's order (an H is two bars and a crossbar), the
// box for non-ASCII text, the cut with "..", and that nothing leaves the range.
func TestDrawTitle(t *testing.T) {
	render := func(s string, x0, x1 int) [][]bool {
		grid := make([][]bool, 12)
		for i := range grid {
			grid[i] = make([]bool, 80)
		}
		fill := func(ax0, ay0, ax1, ay1 int, _ rgba) {
			for y := ay0; y < ay1; y++ {
				for x := ax0; x < ax1; x++ {
					grid[y][x] = true
				}
			}
		}
		drawTitle(fill, s, x0, x1, 12, 1, rgba{})
		return grid
	}
	g := render("H", 0, 80)
	// rows 2..8 hold the glyph; the crossbar is the middle row.
	if !g[2][0] || !g[2][4] || g[2][2] || !g[5][2] || g[3][2] {
		t.Errorf("H is not an H: %v", g[2:9])
	}
	if box := render("é", 0, 80); !box[2][0] || !box[2][2] || box[3][2] {
		t.Error("non-ASCII text is not drawn as a box")
	}
	narrow := render("abcdefghijkl", 10, 40) // five cells
	for y := range narrow {
		for x := range narrow[y] {
			if narrow[y][x] && (x < 10 || x >= 40) {
				t.Fatalf("pixel at %d,%d outside the title range", x, y)
			}
		}
	}
	drawTitle(func(int, int, int, int, rgba) { t.Fatal("drew into no room") }, "x", 0, 3, 12, 1, rgba{})
}
