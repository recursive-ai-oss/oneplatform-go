package backend

import "math"

// Limits are the smallest and largest content size of a window in logical
// pixels, 0 for none.
type Limits struct{ MinW, MinH, MaxW, MaxH int }

// Limits returns the spec's size limits.
func (s WindowSpec) Limits() Limits { return Limits{s.MinW, s.MinH, s.MaxW, s.MaxH} }

// Pixels returns the limits in physical pixels at a scale. Rounding to the
// nearest keeps a minimum no larger than a maximum that it did not exceed
// before, and a limit that is set stays set.
func (l Limits) Pixels(scale float64) Limits {
	for _, v := range []*int{&l.MinW, &l.MinH, &l.MaxW, &l.MaxH} {
		if *v > 0 {
			*v = max(int(math.Round(float64(*v)*scale)), 1)
		}
	}
	return l
}
