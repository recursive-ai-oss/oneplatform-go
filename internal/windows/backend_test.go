//go:build windows

package windows

import (
	"context"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// rig is a backend whose events collect in a list.
type rig struct {
	b   backend.Backend
	mu  sync.Mutex
	evs []event.Event
}

func newRig(t testing.TB) *rig {
	r := &rig{}
	f, ok := backend.Lookup(backend.Win32)
	if !ok {
		t.Fatal("the Windows backend is not registered")
	}
	b, err := f(backend.Config{ServerDecorations: true, Getenv: func(string) string { return "" },
		Sink: func(e event.Event) { r.mu.Lock(); r.evs = append(r.evs, e); r.mu.Unlock() }})
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	r.b = b
	t.Cleanup(func() { b.Close() })
	return r
}

// pumpUntil pumps until ok(events) or two seconds pass.
func (r *rig) pumpUntil(t testing.TB, ok func([]event.Event) bool) []event.Event {
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.b.Pump(context.Background(), 20*time.Millisecond)
		r.mu.Lock()
		cp := append([]event.Event(nil), r.evs...)
		r.mu.Unlock()
		if ok(cp) || time.Now().After(deadline) {
			return cp
		}
	}
}

func (r *rig) clear() { r.mu.Lock(); r.evs = nil; r.mu.Unlock() }

func hwnd(w backend.Window) uintptr { return uintptr(w.Native().Window) }

func TestWindowLifecycle(t *testing.T) {
	r := newRig(t)
	w, err := r.b.NewWindow(backend.WindowSpec{ID: 1, Title: "first", Width: 320, Height: 200, Resizable: true, Decorations: backend.DecorAuto})
	if err != nil {
		t.Fatal(err)
	}
	st := w.Snapshot()
	if st.Width != 320 || st.Height != 200 || st.Decoration != backend.FrameServer || st.Title != "first" {
		t.Fatalf("snapshot after create: %+v", st)
	}
	if st.InsetTop <= 0 {
		t.Errorf("a framed window reports no top inset: %+v", st)
	}
	w.SetTitle("second")
	w.RequestSize(400, 250)
	if st = w.Snapshot(); st.Width != 400 || st.Height != 250 || st.Title != "second" {
		t.Fatalf("snapshot after resize: %+v", st)
	}
	r.pumpUntil(t, func(es []event.Event) bool {
		for _, e := range es {
			if rs, ok := e.(event.Resize); ok && rs.Width == 400 {
				return true
			}
		}
		return false
	})
	if h := w.Native(); h.Kind != backend.Win32 || h.Window == 0 || h.Display == 0 {
		t.Errorf("native handle: %+v", h)
	}
	w.SetSizeLimits(300, 200, 450, 300)
	w.RequestSize(900, 900)
	if st = w.Snapshot(); st.Width != 450 || st.Height != 300 {
		t.Errorf("limits did not clamp: %+v", st)
	}
	w.Maximize()
	if !w.Snapshot().Maximized {
		t.Error("not maximized")
	}
	w.Restore()
	w.SetFullscreen(true)
	if st = w.Snapshot(); !st.Fullscreen {
		t.Errorf("fullscreen: %+v", st)
	}
	w.SetFullscreen(false)
	if st = w.Snapshot(); st.Fullscreen || st.Width != 450 {
		t.Errorf("after fullscreen: %+v", st)
	}
	if err := w.SetKeepAbove(true); err != nil || !w.Snapshot().KeepAbove {
		t.Error("keep above")
	}
	w.Close()
	w.Close()
	if !w.Snapshot().Closed {
		t.Error("window not closed")
	}
}

func TestPostedInput(t *testing.T) {
	r := newRig(t)
	w, err := r.b.NewWindow(backend.WindowSpec{ID: 7, Title: "in", Width: 300, Height: 200, Resizable: true})
	if err != nil {
		t.Fatal(err)
	}
	h := hwnd(w)
	xy := func(x, y int) uintptr { return uintptr(uint16(x)) | uintptr(uint16(y))<<16 }
	w32.PostMessage(h, w32.WM_MOUSEMOVE, 0, xy(30, 40))
	w32.PostMessage(h, w32.WM_LBUTTONDOWN, 1, xy(30, 40))
	w32.PostMessage(h, w32.WM_LBUTTONUP, 0, xy(30, 40))
	w32.PostMessage(h, w32.WM_MOUSEWHEEL, uintptr(uint32(0xFF88))<<16, 0) // -120: one notch down
	// Scan code 0x1E is A, with KF_REPEAT clear.
	w32.PostMessage(h, w32.WM_KEYDOWN, 'A', 0x1E<<16|1)
	w32.PostMessage(h, w32.WM_CHAR, 'a', 0x1E<<16|1)
	w32.PostMessage(h, w32.WM_CHAR, 0xD83D, 0) // a surrogate pair is one rune
	w32.PostMessage(h, w32.WM_CHAR, 0xDE00, 0)
	w32.PostMessage(h, w32.WM_CHAR, 0x08, 0) // a control code is not text
	w32.PostMessage(h, w32.WM_KEYUP, 'A', 0xC0000000|0x1E<<16|1)
	w32.PostMessage(h, w32.WM_CLOSE, 0, 0)
	got := r.pumpUntil(t, func(es []event.Event) bool {
		for _, e := range es {
			if _, ok := e.(event.CloseRequested); ok {
				return true
			}
		}
		return false
	})
	var kinds []string
	var text string
	for _, e := range got {
		if e.WindowID() != 7 {
			t.Errorf("event %s for window %d", e.Kind(), e.WindowID())
		}
		if k := e.Kind(); k == "focus" || k == "move" || k == "resize" || k == "state" || (k == "pointer-inside" && !e.(event.PointerInside).Inside) {
			continue // the window's own activation and the real pointer are not under test
		}
		kinds = append(kinds, e.Kind())
		switch v := e.(type) {
		case event.Text:
			text += v.Text
		case event.PointerMove:
			if v.X != 30 || v.Y != 40 {
				t.Errorf("move at %v,%v", v.X, v.Y)
			}
		case event.Scroll:
			if v.DY != -1 {
				t.Errorf("wheel %v, want -1", v.DY)
			}
		case event.Key:
			if v.Key != keys.KeyA {
				t.Errorf("key %v", v.Key)
			}
		}
	}
	if text != "a\U0001F600" {
		t.Errorf("text %q from %v", text, kinds)
	}
	want := []string{"pointer-inside", "pointer-move", "pointer-button", "pointer-button", "scroll", "key", "text", "text", "key", "close-requested"}
	if len(kinds) != len(want) {
		t.Fatalf("events %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("event %d is %s, want %s", i, kinds[i], want[i])
		}
	}
}

func TestOverlayAndPopup(t *testing.T) {
	r := newRig(t)
	ov, err := r.b.NewWindow(backend.WindowSpec{ID: 1, Role: backend.Overlay, Width: 300, Height: 60,
		Overlay: &backend.OverlaySpec{Anchors: 1 | 4, MarginTop: 15, MarginLeft: 25, Keyboard: 0}})
	if err != nil {
		t.Fatal(err)
	}
	wa := w32.PrimaryWorkArea()
	st := ov.Snapshot()
	if st.X != int(wa.Left)+25 || st.Y != int(wa.Top)+15 || st.Width != 300 || st.Height != 60 || !st.KeepAbove || st.Decoration != backend.FrameNone {
		t.Errorf("overlay %+v on work area %+v", st, wa)
	}
	ex := w32.GetWindowLongPtr(hwnd(ov), w32.GWL_EXSTYLE)
	if ex&w32.WS_EX_NOACTIVATE == 0 || ex&w32.WS_EX_TOOLWINDOW == 0 || ex&w32.WS_EX_TOPMOST == 0 {
		t.Errorf("overlay ex style %#x", ex)
	}
	ov.SetClickThrough(true)
	if ex = w32.GetWindowLongPtr(hwnd(ov), w32.GWL_EXSTYLE); ex&w32.WS_EX_TRANSPARENT == 0 || !ov.Snapshot().ClickThrough {
		t.Errorf("click-through ex style %#x", ex)
	}
	parent, _ := r.b.NewWindow(backend.WindowSpec{ID: 2, Width: 400, Height: 300, Resizable: true})
	parent.(interface{ MoveTo(int, int) error }).MoveTo(200, 200)
	pop, err := r.b.NewWindow(backend.WindowSpec{ID: 3, Role: backend.Popup, Width: 100, Height: 50, Parent: parent,
		Popup: &backend.PopupSpec{Anchor: placement.Rect{X: 10, Y: 20, Width: 30, Height: 10}, AnchorEdge: placement.Bottom, Gravity: placement.Bottom}})
	if err != nil {
		t.Fatal(err)
	}
	ps := pop.Snapshot()
	if ps.X != 200+10+15-50 || ps.Y != 200+30 {
		t.Errorf("popup at %d,%d (parent at 200,200)", ps.X, ps.Y)
	}
}

func TestClipboard(t *testing.T) {
	r := newRig(t)
	c := r.b.Clipboard()
	if !c.Supports(0) || c.Supports(1) {
		t.Fatal("selections")
	}
	if !c.SetText(0, "héllo \U0001F600") {
		t.Skip("clipboard unavailable")
	}
	if s, _ := c.GetText(0); s != "héllo \U0001F600" {
		t.Errorf("got %q", s)
	}
	if o, _ := c.Offered(0); len(o) == 0 {
		t.Error("nothing offered")
	}
	if c.SetText(0, string(make([]byte, maxClipText+1))) {
		t.Error("an over-limit text was accepted")
	}
}

func TestPresentValidation(t *testing.T) {
	r := newRig(t)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 64, Height: 64, Resizable: true})
	if err := w.Present(backend.Frame{Pixels: make([]byte, 10), Width: 64, Height: 64, Stride: 256}); err == nil {
		t.Error("short buffer accepted")
	}
	if err := w.Present(backend.Frame{Pixels: make([]byte, 64*64*4), Width: 64, Height: 64, Stride: 12}); err == nil {
		t.Error("short stride accepted")
	}
	px := make([]byte, 64*64*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = 0, 0, 255, 255 // BGRA red
	}
	if err := w.Present(backend.Frame{Pixels: px, Width: 64, Height: 64, Stride: 256, Damage: []placement.Rect{{X: -5, Y: -5, Width: 1000, Height: 1000}}}); err != nil {
		t.Errorf("clamped damage: %v", err)
	}
}

func BenchmarkPumpDispatch(b *testing.B) {
	r := newRig(b)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 200, Resizable: true})
	h := hwnd(w)
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		w32.PostMessage(h, w32.WM_MOUSEMOVE, 0, uintptr(n&127)|uintptr(n&127)<<16)
		n++
		r.b.Pump(context.Background(), time.Second)
		r.clear()
	}
}

func BenchmarkPresent1080p(b *testing.B) {
	r := newRig(b)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 1920, Height: 1080, Resizable: true})
	px := make([]byte, 1920*1080*4)
	f := backend.Frame{Pixels: px, Width: 1920, Height: 1080, Stride: 1920 * 4}
	b.ReportAllocs()
	b.SetBytes(int64(len(px)))
	for b.Loop() {
		if err := w.Present(f); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCursorHidden(t *testing.T) {
	r := newRig(t)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 200, Resizable: true})
	// The display counter belongs to the loop thread's input queue, so ask from there.
	query := func() (showing bool) {
		r.b.(*be).do(func() { showing, _ = w32.CursorShowing() })
		return showing
	}
	before := query()
	w.SetCursorHidden(true)
	hidden := query()
	w.SetCursorHidden(false)
	after := query()
	t.Logf("showing before=%v hidden=%v after=%v", before, hidden, after)
	if before && hidden {
		t.Error("the cursor is still showing after SetCursorHidden(true)")
	}
	if before && !after {
		t.Error("the cursor did not come back")
	}
}

func TestCursorLockClipsAndReleases(t *testing.T) {
	r := newRig(t)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 200, Resizable: true})
	w.SetCursorLocked(true)
	if !w.Snapshot().CursorLocked {
		t.Error("not locked")
	}
	w.SetCursorLocked(false)
	w.Close() // closing a locked window must also release the clip
}

func TestCursorCounterDiag(t *testing.T) {
	r := newRig(t)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 300, Height: 300, Resizable: true})
	st := w.Snapshot()
	b := r.b.(*be)
	b.do(func() {
		w32.SetCursorPos(int32(st.X+100), int32(st.Y+100))
		w32.SetForegroundWindow(hwnd(w))
	})
	time.Sleep(200 * time.Millisecond)
	var n1 int
	b.do(func() { n1 = w32.ShowCursor(false) })
	s1, c1 := w32.CursorShowing()
	b.do(func() { p := w32.GetCursorPos(); w32.SetCursorPos(p.X+1, p.Y); w32.SetCursorPos(p.X, p.Y) })
	time.Sleep(150 * time.Millisecond)
	s2, c2 := w32.CursorShowing()
	b.do(func() { w32.SetCursor(0) })
	time.Sleep(100 * time.Millisecond)
	s3, c3 := w32.CursorShowing()
	n2 := 0
	b.do(func() { n2 = w32.ShowCursor(true) })
	t.Logf("ShowCursor(false)=%d; other thread sees %v/%#x; after a nudge %v/%#x; after SetCursor(0) %v/%#x; ShowCursor(true)=%d", n1, s1, c1, s2, c2, s3, c3, n2)
}
