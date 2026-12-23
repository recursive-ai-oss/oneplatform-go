//go:build linux

package wl

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/placement"
)

// These tests talk to a real compositor: they run when
// ONEPLATFORM_WAYLAND_SOCKET names the socket of a compositor started for the
// purpose (a nested or headless one, never a person's desktop) and skip
// otherwise.
func testDisplay(t *testing.T) *Display {
	t.Helper()
	path := os.Getenv("ONEPLATFORM_WAYLAND_SOCKET")
	if path == "" {
		t.Skip("ONEPLATFORM_WAYLAND_SOCKET not set: no compositor to test against")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := Open(ctx, WithConnectOptions(wayland.WithDisplay(path)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// until steps the loop until cond holds.
func until(t *testing.T, d *Display, what string, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for !cond() {
		if err := d.Step(ctx); err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
	}
}

func solid(w, h int, b, g, r byte) Image {
	pix := make([]byte, w*h*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+1], pix[i+2], pix[i+3] = b, g, r, 0xff
	}
	return Image{Pix: pix, Width: w, Height: h, Stride: w * 4}
}

func TestToplevelPresent(t *testing.T) {
	d := testDisplay(t)
	w, err := d.NewToplevel(Config{Title: "wl test", AppID: "org.example.wltest", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var resized ResizeEvent
	frames := 0
	w.SetHandler(func(e Event) {
		switch e := e.(type) {
		case ResizeEvent:
			resized = e
		case FrameEvent:
			frames++
		}
	})
	until(t, d, "first configure", func() bool { return resized.Width > 0 })
	pw, ph := w.PixelSize()
	t.Logf("content %dx%d pixels %dx%d csd=%v scale=%v", resized.Width, resized.Height, pw, ph, w.ClientSideFrame(), w.Scale())
	if err := w.Present(solid(pw, ph, 0x30, 0x60, 0xc0)); err != nil {
		t.Fatal(err)
	}
	until(t, d, "frame callback", func() bool { return frames > 0 })
	if os.Getenv("ONEPLATFORM_WL_HOLD") != "" { // leave the window up for a capture
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = d.Run(ctx)
	}
	// A second present reuses a buffer: damage only part of it.
	if err := w.Present(solid(pw, ph, 0, 0xff, 0), placement.Rect{X: 10, Y: 10, Width: 20, Height: 20}); err != nil {
		t.Fatal(err)
	}
	until(t, d, "second frame", func() bool { return frames > 1 })
}

func TestPresentBeforeConfigure(t *testing.T) {
	d := testDisplay(t)
	w, err := d.NewToplevel(Config{Title: "early"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Present(solid(4, 4, 0, 0, 0)); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("got %v, want ErrNotConfigured", err)
	}
}

func TestPopup(t *testing.T) {
	d := testDisplay(t)
	w, err := d.NewToplevel(Config{Title: "parent", Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ready := false
	w.SetHandler(func(e Event) {
		if _, ok := e.(ResizeEvent); ok {
			ready = true
		}
	})
	until(t, d, "parent configure", func() bool { return ready })
	pw, ph := w.PixelSize()
	if err := w.Present(solid(pw, ph, 0xff, 0xff, 0xff)); err != nil {
		t.Fatal(err)
	}
	p, err := d.NewPopup(w, placement.Below(placement.Rect{X: 20, Y: 20, Width: 100, Height: 30}, placement.Size{Width: 80, Height: 60}), false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var cfg PopupConfigureEvent
	got := false
	p.SetHandler(func(e Event) {
		if c, ok := e.(PopupConfigureEvent); ok {
			cfg, got = c, true
		}
	})
	until(t, d, "popup configure", func() bool { return got && p.Configured() })
	want := placement.Below(placement.Rect{X: 20, Y: 20, Width: 100, Height: 30}, placement.Size{Width: 80, Height: 60}).Solve()
	if cfg.X != want.X || cfg.Y != want.Y || cfg.Width != 80 || cfg.Height != 60 {
		t.Fatalf("popup configured at %+v, placement says %+v", cfg, want)
	}
}

func TestLayerOrUnsupported(t *testing.T) {
	d := testDisplay(t)
	l, err := d.NewLayer(LayerConfig{Namespace: "test", Layer: 3, Anchor: 1 | 4, Width: 120, Height: 40, Margin: [4]int{10, 0, 0, 10}})
	if err != nil {
		if !d.Has("zwlr_layer_shell_v1") && errors.Is(err, ErrUnsupported) {
			t.Skip("no layer shell")
		}
		t.Fatal(err)
	}
	defer l.Close()
	ok := false
	l.SetHandler(func(e Event) {
		if r, is := e.(ResizeEvent); is && r.Width == 120 && r.Height == 40 {
			ok = true
		}
	})
	until(t, d, "layer configure", func() bool { return ok })
}

func TestClipboardOwn(t *testing.T) {
	d := testDisplay(t)
	if d.Seat() == nil || d.Seat().Clipboard() == nil {
		t.Skip("no seat")
	}
	sel := d.Seat().Clipboard()
	if err := sel.Set(map[string][]byte{"text/plain;charset=utf-8": []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	var got []byte
	var gerr error
	done := false
	sel.ReadAsync("text/plain;charset=utf-8", 0, func(b []byte, err error) { got, gerr, done = b, err, true })
	until(t, d, "read", func() bool { return done })
	if gerr != nil || !bytes.Equal(got, []byte("hello")) {
		t.Fatalf("read %q, %v", got, gerr)
	}
}

func TestDmabufFormats(t *testing.T) {
	d := testDisplay(t)
	if !d.Has("zwp_linux_dmabuf_v1") {
		t.Skip("no linux-dmabuf")
	}
	t.Logf("%d formats, device % x", len(d.DmabufFormats()), d.DmabufDevice())
	if len(d.DmabufFormats()) == 0 {
		t.Fatal("compositor offers linux-dmabuf but no formats")
	}
}

// TestClipboardForeign waits for another client to take the clipboard (run a
// second client against the same compositor meanwhile) and reads it. It is
// skipped unless ONEPLATFORM_WL_FOREIGN is set, because it needs that client.
func TestClipboardForeign(t *testing.T) {
	if os.Getenv("ONEPLATFORM_WL_FOREIGN") == "" {
		t.Skip("ONEPLATFORM_WL_FOREIGN not set")
	}
	d := testDisplay(t)
	sel := d.Seat().Clipboard()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	for len(sel.Offered()) == 0 {
		if err := d.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("offered %v", sel.Offered())
	b, err := sel.ReadNow(ctx, "text/plain;charset=utf-8", 0)
	t.Logf("read %q, %v", b, err)
}

// TestPointerLockLive locks the pointer over a window once an input device
// exists (run witness input meanwhile); it needs ONEPLATFORM_WL_FOREIGN.
func TestPointerLockLive(t *testing.T) {
	if os.Getenv("ONEPLATFORM_WL_FOREIGN") == "" {
		t.Skip("ONEPLATFORM_WL_FOREIGN not set")
	}
	d := testDisplay(t)
	w, err := d.NewToplevel(Config{Title: "lock", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	rel := 0
	w.SetHandler(func(e Event) {
		switch e := e.(type) {
		case ResizeEvent:
			w.Present(solid(e.Width, e.Height, 1, 2, 3))
		case PointerEvent:
			if e.Kind == PointerRelative {
				rel++
				t.Logf("relative %v,%v", e.DX, e.DY)
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	locked := false
	for rel == 0 {
		if d.Seat().HasPointer() && !locked {
			err := d.Seat().Lock(w)
			t.Logf("Lock: %v", err)
			locked = err == nil
		}
		if err := d.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// TestClipboardServe takes the clipboard and serves it for a few seconds so a
// second client can read it (ONEPLATFORM_WL_FOREIGN, with ONEPLATFORM_WL_TEXT).
func TestClipboardServe(t *testing.T) {
	if os.Getenv("ONEPLATFORM_WL_FOREIGN") == "" {
		t.Skip("ONEPLATFORM_WL_FOREIGN not set")
	}
	d := testDisplay(t)
	sel := d.Seat().Clipboard()
	for _, text := range []string{"x", os.Getenv("ONEPLATFORM_WL_TEXT")} {
		if err := sel.Set(map[string][]byte{"text/plain;charset=utf-8": []byte(text), "text/plain": []byte(text), "UTF8_STRING": []byte(text), "TEXT": []byte(text), "STRING": []byte(text)}); err != nil {
			t.Fatal(err)
		}
		pctx, pcancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = d.Run(pctx)
		pcancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_ = d.Run(ctx)
}
