package oneplatform

import "testing"

// A size is in logical pixels unless it was asked for in physical ones, the
// later request winning, and the size limits stay logical either way.
func TestWindowSizeUnit(t *testing.T) {
	for _, c := range []struct {
		name   string
		opts   []WindowOption
		pixels bool
	}{
		{"default", nil, false},
		{"logical", []WindowOption{WithSize(10, 20)}, false},
		{"pixels", []WindowOption{WithPixelSize(10, 20), WithMinSize(1, 2)}, true},
		{"logical after pixels", []WindowOption{WithPixelSize(10, 20), WithSize(10, 20)}, false},
	} {
		cfg := defaultWindowConfig()
		for _, o := range c.opts {
			o(&cfg)
		}
		if cfg.spec.Pixels != c.pixels {
			t.Errorf("%s: size in pixels %v, want %v", c.name, cfg.spec.Pixels, c.pixels)
		}
	}
}
