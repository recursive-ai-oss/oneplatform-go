package backend

import "testing"

func TestLimitsInPixels(t *testing.T) {
	spec := WindowSpec{Width: 800, Height: 600, Pixels: true, MinW: 300, MinH: 201, MaxW: 600}
	for _, c := range []struct {
		name      string
		got, want Limits
	}{
		{"logical whatever the unit of the size", spec.Limits(), Limits{300, 201, 600, 0}},
		{"in pixels", spec.Limits().Pixels(1.5), Limits{450, 302, 900, 0}},
		{"a tiny limit stays set", Limits{MinW: 1}.Pixels(0.25), Limits{MinW: 1}},
	} {
		if c.got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, c.got, c.want)
		}
	}
}
