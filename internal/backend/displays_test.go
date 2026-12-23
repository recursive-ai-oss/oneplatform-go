package backend

import (
	"testing"

	"recursiveai.org/go/oneplatform/placement"
)

func TestDisplayWatch(t *testing.T) {
	rect := func(x, w int) placement.Rect { return placement.Rect{X: x, Width: w, Height: 1080} }
	one := Display{Name: "A", Bounds: rect(0, 1920), WorkArea: rect(0, 1920), Scale: 1, Primary: true}
	two := Display{Name: "B", Bounds: rect(1920, 1920), WorkArea: rect(1920, 1920), Scale: 1}
	with := func(d Display, edit func(*Display)) Display { edit(&d); return d }
	var w DisplayWatch
	w.Changed([]Display{one})
	for _, c := range []struct {
		name string
		now  []Display
		want bool
	}{
		{"nothing", []Display{one}, false},
		{"work area", []Display{with(one, func(d *Display) { d.WorkArea.Height = 1040 })}, false},
		{"added", []Display{one, two}, true},
		{"said again", []Display{one, two}, false},
		{"listed in another order", []Display{two, one}, false},
		{"moved", []Display{one, with(two, func(d *Display) { d.Bounds.X = -1920 })}, true},
		{"resized", []Display{one, with(two, func(d *Display) { d.Bounds.Width = 2560 })}, true},
		{"rescaled", []Display{one, with(two, func(d *Display) { d.Bounds.Width, d.Scale = 2560, 1.5 })}, true},
		{"other primary", []Display{with(one, func(d *Display) { d.Primary = false }),
			with(two, func(d *Display) { d.Bounds.Width, d.Scale, d.Primary = 2560, 1.5, true })}, true},
		{"removed", []Display{one}, true},
		{"all gone", nil, true},
		{"still gone", []Display{}, false},
		{"back", []Display{one}, true},
	} {
		if got := w.Changed(c.now); got != c.want {
			t.Errorf("%s: changed %v", c.name, got)
		}
	}
}
