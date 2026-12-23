//go:build linux

package wl

import (
	"context"
	"fmt"
	"testing"
)

// scaled answers the requests that sizing a window involves.
func (s *dragCompositor) scaled(iface string, id, op uint32, arg []byte) bool {
	u := func(i int) uint32 { return word32(arg, i) }
	role := func(match func(*testRole) bool) (uint32, *testRole) {
		for surf, r := range s.roles {
			if match(r) {
				return surf, r
			}
		}
		return 0, nil
	}
	switch {
	case iface == "wp_fractional_scale_manager_v1" && op == 1:
		s.ids[u(0)] = "wp_fractional_scale_v1"
		s.mu.Lock()
		s.fraction = u(0)
		s.mu.Unlock()
		if !s.late {
			s.event(u(0), 0, word(nil, s.scale))
		}
	case iface == "xdg_wm_base" && op == 2:
		s.ids[u(0)] = "xdg_surface"
		s.roles[u(1)] = &testRole{xdg: u(0)}
	case iface == "xdg_surface" && op == 1:
		s.ids[u(0)] = "xdg_toplevel"
		if _, r := role(func(r *testRole) bool { return r.xdg == id }); r != nil {
			r.top = u(0)
		}
	case iface == "zwlr_layer_shell_v1" && op == 0:
		s.ids[u(0)] = "zwlr_layer_surface_v1"
		s.roles[u(1)] = &testRole{layer: u(0)}
	case iface == "zwlr_layer_surface_v1" && op == 0:
		if _, r := role(func(r *testRole) bool { return r.layer == id }); r != nil {
			r.w, r.h = u(0), u(1)
		}
	case iface == "wl_surface" && op == 6: // commit
		r := s.roles[id]
		if r == nil || r.configured {
			return false
		}
		r.configured = true
		if r.layer != 0 {
			s.event(r.layer, 0, word(nil, 1, r.w, r.h))
		} else {
			s.event(r.top, 0, word(nil, 0, 0, 0)) // the client picks the size
			s.event(r.xdg, 0, word(nil, 1))
		}
	default:
		return false
	}
	return true
}

func (s *dragCompositor) sendScale(n uint32) {
	s.mu.Lock()
	id := s.fraction
	s.mu.Unlock()
	s.event(id, 0, word(nil, n))
}

func settle(t *testing.T, d *Display, ctx context.Context) {
	t.Helper()
	for range 3 {
		if err := d.Roundtrip(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func present(t *testing.T, w *Window) {
	t.Helper()
	pw, ph := w.PixelSize()
	if err := w.Present(Image{Pix: make([]byte, pw*ph*4), Width: pw, Height: ph, Stride: pw * 4}); err != nil {
		t.Fatal(err)
	}
}

func wantPixels(t *testing.T, w *Window, width, height int) {
	t.Helper()
	if pw, ph := w.PixelSize(); !w.Configured() || pw != width || ph != height {
		lw, lh := w.Size()
		t.Errorf("%d x %d pixels (%d x %d logical at %v), want %d x %d", pw, ph, lw, lh, w.Scale(), width, height)
	}
}

// A backend's first guess uses the output's whole-number scale, 2 on an output
// at 1.25 or 1.5.
func guess(px int) int { return (px + 1) / 2 }

func TestSizeInPixels(t *testing.T) {
	for _, c := range []struct {
		scale  uint32
		w, h   int
		pw, ph int
	}{
		{150, 600, 450, 600, 450},
		{180, 600, 450, 600, 450},
		{240, 600, 450, 600, 450},
		// No whole logical width is 400 pixels at 1.5: the next one up.
		{180, 400, 300, 401, 300},
	} {
		for _, overlay := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%dx%d/overlay=%v", c.scale, c.w, c.h, overlay), func(t *testing.T) {
				_, d, ctx := testServer(t, &dragCompositor{scale: c.scale})
				var w *Window
				var err error
				if overlay {
					w, err = d.NewLayer(LayerConfig{Width: guess(c.w), Height: guess(c.h), PixelWidth: c.w, PixelHeight: c.h})
				} else {
					w, err = d.NewToplevel(Config{Width: guess(c.w), Height: guess(c.h), PixelWidth: c.w, PixelHeight: c.h})
				}
				if err != nil {
					t.Fatal(err)
				}
				settle(t, d, ctx)
				wantPixels(t, w, c.pw, c.ph)
				present(t, w)
			})
		}
	}
}

// A scale announced only after the first frame corrects the size once; a later
// change of scale keeps the logical size.
func TestSizeInPixelsScaleAfterFirstFrame(t *testing.T) {
	s, d, ctx := testServer(t, &dragCompositor{scale: 180, late: true})
	w, err := d.NewToplevel(Config{Width: 300, Height: 225, PixelWidth: 600, PixelHeight: 450})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, d, ctx)
	present(t, w)
	s.sendScale(180)
	settle(t, d, ctx)
	wantPixels(t, w, 600, 450)
	s.sendScale(240)
	settle(t, d, ctx)
	wantPixels(t, w, 800, 600)
}
