//go:build linux

package wl

import (
	"context"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/placement"
)

func benchDisplay(b *testing.B) *Display {
	b.Helper()
	path := os.Getenv("ONEPLATFORM_WAYLAND_SOCKET")
	if path == "" {
		b.Skip("ONEPLATFORM_WAYLAND_SOCKET not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := Open(ctx, WithConnectOptions(wayland.WithDisplay(path)))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { d.Close() })
	return d
}

func stepUntil(b *testing.B, d *Display, cond func() bool) {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for !cond() {
		if err := d.Step(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkPresent1080Damage presents a 1920x1080 frame with a 64x64 damage
// rectangle and waits for the compositor's frame callback, the cost of one
// small update on a full-HD window. Indicative: it includes the compositor.
func BenchmarkPresent1080Damage(b *testing.B) {
	d := benchDisplay(b)
	w, err := d.NewToplevel(Config{Title: "bench", Width: 1920, Height: 1080})
	if err != nil {
		b.Fatal(err)
	}
	defer w.Close()
	frames := 0
	w.SetHandler(func(e Event) {
		if _, ok := e.(FrameEvent); ok {
			frames++
		}
	})
	stepUntil(b, d, func() bool { return w.Configured() })
	cw, ch := w.PixelSize()
	img := solid(cw, ch, 0x40, 0x40, 0x40)
	if err := w.Present(img); err != nil {
		b.Fatal(err)
	}
	stepUntil(b, d, func() bool { return frames > 0 })
	b.ReportAllocs()
	b.SetBytes(int64(cw * ch * 4))
	dmg := placement.Rect{X: 100, Y: 100, Width: 64, Height: 64}
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		want := frames + 1
		img.Pix[(100*cw+100)*4] = byte(i)
		if err := w.Present(img, dmg); err != nil {
			stepUntil(b, d, func() bool { return !w.WouldBlock(false) })
			if err := w.Present(img, dmg); err != nil {
				b.Fatal(err)
			}
			continue
		}
		stepUntil(b, d, func() bool { return frames >= want })
	}
}

// BenchmarkConfigureToFirstFrame times creating a toplevel until its first
// frame callback: configure round trip, first present and compositor
// acknowledgement. Indicative: it includes the compositor.
func BenchmarkConfigureToFirstFrame(b *testing.B) {
	d := benchDisplay(b)
	b.ReportAllocs()
	for b.Loop() {
		w, err := d.NewToplevel(Config{Title: "bench", Width: 400, Height: 300})
		if err != nil {
			b.Fatal(err)
		}
		frames := 0
		w.SetHandler(func(e Event) {
			switch e.(type) {
			case ResizeEvent:
				pw, ph := w.PixelSize()
				if err := w.Present(solid(pw, ph, 1, 2, 3)); err != nil {
					b.Error(err)
				}
			case FrameEvent:
				frames++
			}
		})
		stepUntil(b, d, func() bool { return frames > 0 })
		w.Close()
		_ = d.Roundtrip(context.Background())
	}
}

// BenchmarkDispatchRoundtrip times one wl_display.sync round trip: wire
// write, compositor turn, event read and dispatch.
func BenchmarkDispatchRoundtrip(b *testing.B) {
	d := benchDisplay(b)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		if err := d.Roundtrip(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFrameDraw paints a full-HD client-side frame: no compositor.
func BenchmarkFrameDraw(b *testing.B) {
	const w, h = 1920, 1080
	pix := make([]byte, w*4*h)
	b.ReportAllocs()
	for b.Loop() {
		drawFrame(pix, w*4, w, h, 1, true, false, false, "Title")
	}
}
