//go:build linux

package wl

import "testing"

// xdg_toplevel size limits are surface coordinates, which are logical: the
// scale does not enter into them.
func TestSurfaceLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  Config
		want [4]int32
	}{
		{"limits", Config{MinWidth: 300, MinHeight: 201, MaxWidth: 600}, [4]int32{300, 201, 600, 0}},
		{"a fixed size", Config{Width: 300, Height: 200, NoResize: true}, [4]int32{300, 200, 300, 200}},
	} {
		w := &Window{scale: 1.5, cfg: c.cfg}
		var got [4]int32
		got[0], got[1], got[2], got[3] = w.surfaceLimits()
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
