//go:build linux

package wlbackend

import (
	"context"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"
)

// These tests need a compositor started for the purpose: they run when
// ONEPLATFORM_WAYLAND_SOCKET names its socket and skip otherwise.
func openTest(t *testing.T) (backend.Backend, *[]event.Event) {
	t.Helper()
	path := os.Getenv("ONEPLATFORM_WAYLAND_SOCKET")
	if path == "" {
		t.Skip("ONEPLATFORM_WAYLAND_SOCKET not set: no compositor to test against")
	}
	var evs []event.Event
	f, _ := backend.Lookup(backend.Wayland)
	b, err := f(backend.Config{DisplayName: path, Getenv: os.Getenv, ServerDecorations: true,
		Sink: func(e event.Event) { evs = append(evs, e) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, &evs
}

func pumpUntil(t *testing.T, b backend.Backend, what string, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for !cond() {
		if err := b.Pump(ctx, 200*time.Millisecond); err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
	}
}

func TestWindowLifecycle(t *testing.T) {
	b, evs := openTest(t)
	w, err := b.NewWindow(backend.WindowSpec{ID: 7, Title: "backend test", AppID: "org.example.wlbackend",
		Width: 320, Height: 240, Logical: true, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	var sz *event.Resize
	find := func() bool {
		for _, e := range *evs {
			if r, ok := e.(event.Resize); ok {
				sz = &r
				return true
			}
		}
		return false
	}
	pumpUntil(t, b, "resize", find)
	if sz.Window != 7 || sz.Width != 320 || sz.Height != 240 {
		t.Fatalf("resize %+v", *sz)
	}
	st := w.Snapshot()
	if st.Decoration != backend.FrameServer && st.Decoration != backend.FrameClient {
		t.Fatalf("decoration %v", st.Decoration)
	}
	pix := make([]byte, 320*240*4)
	for i := range pix {
		pix[i] = 0x80
	}
	if err := w.Present(backend.Frame{Pixels: pix, Width: 320, Height: 240, Stride: 320 * 4}); err != nil {
		t.Fatal(err)
	}
	if err := w.MoveTo(1, 1); err == nil {
		t.Fatal("MoveTo should be unsupported on Wayland")
	}
	if os.Getenv("ONEPLATFORM_WL_HOLD") != "" { // log what a person's input does
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		n := 0
		start := time.Now()
		steps := []func(){func() { w.SetCursorLocked(true); t.Logf("locked=%v", w.Snapshot().CursorLocked) }, func() { w.SetCursorLocked(false) }, w.Maximize, w.Restore, func() { w.SetFullscreen(true) }, func() { w.SetFullscreen(false) }, func() { w.RequestSize(260, 180) }}
		for ctx.Err() == nil {
			_ = b.Pump(ctx, 100*time.Millisecond)
			for ; n < len(*evs); n++ {
				t.Logf("event %s %+v", (*evs)[n].Kind(), (*evs)[n])
				if r, ok := (*evs)[n].(event.Resize); ok {
					p := make([]byte, r.Width*r.Height*4)
					for i := range p {
						p[i] = byte(r.Width)
					}
					_ = w.Present(backend.Frame{Pixels: p, Width: r.Width, Height: r.Height, Stride: r.Width * 4})
				}
			}
			if k := int(time.Since(start) / (3 * time.Second)); k >= 1 && k <= len(steps) && steps[k-1] != nil {
				steps[k-1]()
				steps[k-1] = nil
			}
		}
	}
	w.Close()
}

func TestOverlayAndPopup(t *testing.T) {
	b, evs := openTest(t)
	parent, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "p", Width: 400, Height: 300, Logical: true, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	got := func(id int) func() bool {
		return func() bool {
			for _, e := range *evs {
				if r, ok := e.(event.Resize); ok && r.Window == id {
					return true
				}
			}
			return false
		}
	}
	pumpUntil(t, b, "parent", got(1))
	pop, err := b.NewWindow(backend.WindowSpec{ID: 2, Role: backend.Popup, Width: 90, Height: 50, Logical: true, Parent: parent,
		Popup: &backend.PopupSpec{Anchor: placement.Rect{X: 10, Y: 10, Width: 60, Height: 20},
			AnchorEdge: placement.BottomLeft, Gravity: placement.BottomRight}})
	if err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, b, "popup", got(2))
	if st := pop.Snapshot(); st.PosInParentX != 10 || st.PosInParentY != 30 {
		t.Fatalf("popup at %d,%d want 10,30", st.PosInParentX, st.PosInParentY)
	}
	ov, err := b.NewWindow(backend.WindowSpec{ID: 3, Role: backend.Overlay, Width: 100, Height: 30, Logical: true,
		Overlay: &backend.OverlaySpec{Anchors: 1 | 4, Layer: 1, Namespace: "t", ExclusiveZone: -1}})
	if err != nil {
		var ue *backend.OverlayUnavailableError
		if !asErr(err, &ue) {
			t.Fatal(err)
		}
		t.Skip("no layer shell")
	}
	pumpUntil(t, b, "overlay", got(3))
	ov.Close()
	pop.Close()
	parent.Close()
}

func asErr[T error](err error, target *T) bool {
	e, ok := err.(T)
	if ok {
		*target = e
	}
	return ok
}

func TestClipboardRoundTrip(t *testing.T) {
	b, _ := openTest(t)
	c := b.Clipboard()
	if c == nil || !c.Supports(0) {
		t.Skip("no clipboard")
	}
	if !c.SetText(0, "héllo") {
		t.Fatal("SetText failed")
	}
	got, err := c.GetText(0)
	if err != nil || got != "héllo" {
		t.Fatalf("GetText = %q, %v", got, err)
	}
}

// KeepAbove works on KWin through its scripting interface and answers with the
// typed error elsewhere.
func TestKeepAbove(t *testing.T) {
	b, evs := openTest(t)
	w, err := b.NewWindow(backend.WindowSpec{ID: 9, Title: "k", AppID: "org.example.keepabove", Width: 200, Height: 100, Logical: true, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	pumpUntil(t, b, "resize", func() bool { return len(*evs) > 0 })
	pix := make([]byte, 200*100*4)
	if err := w.Present(backend.Frame{Pixels: pix, Width: 200, Height: 100, Stride: 800}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ { // let the compositor map the window
		_ = b.Pump(context.Background(), 100*time.Millisecond)
	}
	err = w.SetKeepAbove(true)
	var ue *backend.KeepAboveUnavailableError
	switch {
	case err == nil:
		if !w.Snapshot().KeepAbove || !w.Snapshot().CanKeepAbove {
			t.Fatal("state not updated")
		}
		if os.Getenv("ONEPLATFORM_WL_HOLD") != "" {
			time.Sleep(4 * time.Second)
		}
		if err := w.SetKeepAbove(false); err != nil {
			t.Fatal(err)
		}
	case asErr(err, &ue):
		t.Logf("typed error: %v", err)
		if w.Snapshot().CanKeepAbove {
			t.Fatal("CanKeepAbove with a failing route")
		}
	default:
		t.Fatal(err)
	}
}

// TestClipboardServe takes the clipboard like an application does (a window
// with focus, text set twice) and serves it for a few seconds so a second
// client can read it; it needs ONEPLATFORM_WL_FOREIGN.
func TestClipboardServe(t *testing.T) {
	if os.Getenv("ONEPLATFORM_WL_FOREIGN") == "" {
		t.Skip("ONEPLATFORM_WL_FOREIGN not set")
	}
	b, evs := openTest(t)
	w, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "c", AppID: "org.example.clip", Width: 200, Height: 100, Logical: true, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	pumpUntil(t, b, "resize", func() bool { return len(*evs) > 0 })
	for _, text := range []string{"x", ""} {
		if !b.Clipboard().SetText(0, text) {
			t.Fatal("SetText")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_ = b.Pump(ctx, 100*time.Millisecond)
		cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		_ = b.Pump(ctx, 100*time.Millisecond)
	}
}

// TestClipboardReplace: own text, taken over by another client, taken back
// (ONEPLATFORM_WL_FOREIGN; the other client acts at about 1.5 s).
func TestClipboardReplace(t *testing.T) {
	if os.Getenv("ONEPLATFORM_WL_FOREIGN") == "" {
		t.Skip("ONEPLATFORM_WL_FOREIGN not set")
	}
	b, evs := openTest(t)
	w, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "c", AppID: "org.example.clip", Width: 200, Height: 100, Logical: true, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	pumpUntil(t, b, "resize", func() bool { return len(*evs) > 0 })
	b.Clipboard().SetText(0, "mine")
	pumpFor := func(d time.Duration) {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		for ctx.Err() == nil {
			_ = b.Pump(ctx, 50*time.Millisecond)
		}
	}
	pumpFor(3 * time.Second)
	got, err := b.Clipboard().GetText(0)
	t.Logf("after the other client: %q %v", got, err)
	t.Logf("SetText: %v", b.Clipboard().SetText(0, "mine again"))
	pumpFor(5 * time.Second)
}
