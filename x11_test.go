//go:build linux

package oneplatform_test

import (
	"context"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
)

// These tests need an X server of their own: start one, point DISPLAY at it and
// set ONEPLATFORM_X11_TEST=1. Without both they skip.
func x11App(tb testing.TB) *oneplatform.App {
	tb.Helper()
	if os.Getenv("ONEPLATFORM_X11_TEST") != "1" || os.Getenv("DISPLAY") == "" {
		tb.Skip("no X server configured (set DISPLAY and ONEPLATFORM_X11_TEST=1)")
	}
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendX11))
	// A server resets when its last client leaves, and refuses one that
	// arrives during the reset.
	for i := 0; err != nil && i < 20; i++ {
		time.Sleep(100 * time.Millisecond)
		app, err = oneplatform.New(oneplatform.WithBackend(oneplatform.BackendX11))
	}
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { app.Close() })
	return app
}

func TestX11PresentAndHandle(t *testing.T) {
	app := x11App(t)
	w, err := app.NewWindow(oneplatform.WithTitle("t"), oneplatform.WithSize(200, 100))
	if err != nil {
		t.Fatal(err)
	}
	h := w.NativeHandle()
	if h.Display == 0 || h.Window == 0 {
		t.Fatalf("handle %+v", h)
	}
	if !w.CanPresentPixels() {
		t.Fatal("X11 window cannot present pixels")
	}
	if err := w.FillSolid(0xff00ff00); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	{
		wctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		_ = app.Wait(wctx)
		cancel()
	}
	w.Close()
}

func BenchmarkX11CreateToFirstPresent(b *testing.B) {
	app := x11App(b)
	b.ReportAllocs()
	for b.Loop() {
		w, err := app.NewWindow(oneplatform.WithSize(640, 480))
		if err != nil {
			b.Fatal(err)
		}
		if err := w.FillSolid(0xff336699); err != nil {
			b.Fatal(err)
		}
		w.Close()
	}
}

func BenchmarkX11Present1080p(b *testing.B) {
	app := x11App(b)
	w, err := app.NewWindow(oneplatform.WithSize(1920, 1080))
	if err != nil {
		b.Fatal(err)
	}
	pw, ph := w.PixelSize()
	px := make([]byte, pw*ph*4)
	for i := range px {
		px[i] = byte(i)
	}
	b.SetBytes(int64(len(px)))
	b.ReportAllocs()
	for b.Loop() {
		if err := w.Present(oneplatform.Frame{Pix: px, Width: pw, Height: ph}); err != nil {
			b.Fatal(err)
		}
	}
}
