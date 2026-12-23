//go:build windows

package windows

import (
	"testing"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

func TestCentreOverOwner(t *testing.T) {
	work := w32.Rect{Right: 1000, Bottom: 800}
	for _, c := range []struct {
		owner      w32.Rect
		w, h, x, y int32
	}{
		{w32.Rect{Left: 100, Top: 100, Right: 700, Bottom: 500}, 200, 100, 300, 250},
		{w32.Rect{Left: 900, Top: 700, Right: 1100, Bottom: 900}, 300, 200, 700, 600},
		{w32.Rect{Left: 100, Top: 100, Right: 300, Bottom: 300}, 1200, 900, 0, 0},
	} {
		if x, y := centreOver(c.owner, work, c.w, c.h); x != c.x || y != c.y {
			t.Errorf("centreOver(%+v, %d, %d) = %d, %d, want %d, %d", c.owner, c.w, c.h, x, y, c.x, c.y)
		}
	}
}

func TestMaximizedOnWorkArea(t *testing.T) {
	// A monitor left of the primary, with a taskbar at its top.
	mi := w32.MonitorInfo{Monitor: w32.Rect{Left: -1920, Right: 0, Bottom: 1080}, Work: w32.Rect{Left: -1920, Top: 40, Right: 0, Bottom: 1080}}
	var mm w32.MinMaxInfo
	maximizedOnWork(&mm, mi, 8, 8)
	if mm.MaxPosition != (w32.Point{X: -8, Y: 32}) || mm.MaxSize != (w32.Point{X: 1936, Y: 1056}) {
		t.Errorf("position %+v size %+v", mm.MaxPosition, mm.MaxSize)
	}
}
