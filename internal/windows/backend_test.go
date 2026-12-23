//go:build windows

package windows

import (
	"context"
	"math"
	"slices"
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
	b, err := f(backend.Config{Getenv: func(string) string { return "" },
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

// logical is what a length in pixels is in logical pixels at a scale.
func logical(pixels int, scale float32) int {
	return int(math.Round(float64(pixels) / float64(scale)))
}

// pixels is the converse.
func pixels(logical int, scale float32) int {
	return int(math.Round(float64(logical) * float64(scale)))
}

// A window that opens on a monitor whose scale is not the system's, as a
// second screen may, keeps a size in pixels and scales a logical one.
func TestCreateOnAnotherScale(t *testing.T) {
	r := newRig(t)
	b := r.b.(*be)
	b.do(func() { b.dpi = 2 * w32.GetDpiForSystem() })
	for id, inLogical := range []bool{false, true} {
		w, err := b.NewWindow(backend.WindowSpec{ID: event.WindowID(id + 1), Width: 320, Height: 200, Pixels: !inLogical, Resizable: true})
		if err != nil {
			t.Fatal(err)
		}
		wide, high := 320, 200
		if scale := w.Snapshot().Scale; inLogical {
			wide, high = pixels(320, scale), pixels(200, scale)
		}
		if rc, _ := w32.GetClientRect(hwnd(w)); rc.W() != wide || rc.H() != high {
			t.Errorf("logical %v: client area %dx%d pixels, want %dx%d", inLogical, rc.W(), rc.H(), wide, high)
		}
	}
}

// Size limits are logical whatever the unit of the size. The window is told its scale is 2,
// so a mix-up shows on any machine. Its DPI stays the real one: the frame the
// system draws, and so the frame to add to a client size, goes by that.
func TestSizeLimitsUnit(t *testing.T) {
	r := newRig(t)
	b := r.b.(*be)
	for id, inLogical := range []bool{false, true} {
		w, err := b.NewWindow(backend.WindowSpec{ID: event.WindowID(id + 1), Width: 300, Height: 200, Pixels: !inLogical, Resizable: true,
			MinW: 250, MinH: 150, MaxW: 350, MaxH: 250})
		if err != nil {
			t.Fatal(err)
		}
		b.do(func() {
			win := w.(*win)
			win.scale = 2
			fw, fh := win.frameSize()
			outer, _ := w32.GetWindowRect(win.hwnd)
			inner, _ := w32.GetClientRect(win.hwnd)
			if outer.W()-inner.W() != fw || outer.H()-inner.H() != fh {
				t.Errorf("frame is %dx%d pixels, reckoned %dx%d", outer.W()-inner.W(), outer.H()-inner.H(), fw, fh)
			}
		})
		const unit = 2
		for _, c := range []struct{ ask, wide, high int }{{1000, 350, 250}, {10, 250, 150}} {
			w.Resize(c.ask, c.ask)
			if rc, _ := w32.GetClientRect(hwnd(w)); rc.W() != c.wide*unit || rc.H() != c.high*unit {
				t.Errorf("logical %v, asked %d: client area %dx%d pixels, want %dx%d", inLogical, c.ask, rc.W(), rc.H(), c.wide*unit, c.high*unit)
			}
		}
	}
}

// The monitors are listed with the primary first, and a window on it has its
// scale.
func TestDisplays(t *testing.T) {
	r := newRig(t)
	ds := r.b.(backend.DisplayLister).Displays()
	if len(ds) == 0 || !ds[0].Primary {
		t.Fatalf("displays %+v", ds)
	}
	for i, d := range ds {
		if d.Name == "" || d.Scale < 1 || d.Primary != (i == 0) || d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 || d.WorkArea.Intersect(d.Bounds) != d.WorkArea {
			t.Errorf("display %d: %+v", i, d)
		}
	}
	w, err := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Snapshot().Scale; got != ds[0].Scale {
		t.Errorf("window scale %v, primary display %v", got, ds[0].Scale)
	}
	t.Logf("displays %+v", ds)
}

// A message about the screens, sent to the backend's own window, reports a
// change once, with the new list already there, and nothing when the monitors
// are as they were. No display setting is touched: the backend is told it last
// saw no monitors.
func TestDisplaysChanged(t *testing.T) {
	r := newRig(t)
	b := r.b.(*be)
	count := func() (n int) {
		for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); {
			r.b.Pump(context.Background(), 20*time.Millisecond)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, e := range r.evs {
			if _, ok := e.(event.DisplaysChanged); ok {
				n++
			}
		}
		return n
	}
	tell := func(msg uint32) { b.do(func() { w32.SendMessage(b.watcher, msg, 0, 0) }) }
	if n := count(); n != 0 {
		t.Fatalf("%d events at start", n)
	}
	tell(wmDisplayChange)
	tell(wmSettingChange)
	if n := count(); n != 0 {
		t.Fatalf("%d events with nothing changed", n)
	}
	for i, msg := range []uint32{wmDisplayChange, wmSettingChange, w32.WM_DPICHANGED} {
		b.do(func() { b.watch = backend.DisplayWatch{} })
		tell(msg)
		tell(msg)
		if n := count(); n != i+1 {
			t.Fatalf("message %#x: %d events, want %d", msg, n, i+1)
		}
	}
	if len(b.Displays()) == 0 {
		t.Error("no monitors")
	}
	// Closing the hidden window from outside leaves the backend running.
	tell(w32.WM_CLOSE)
	if len(b.Displays()) == 0 {
		t.Error("the loop ended")
	}
}

func TestWindowLifecycle(t *testing.T) {
	r := newRig(t)
	w, err := r.b.NewWindow(backend.WindowSpec{ID: 1, Title: "first", Width: 320, Height: 200, Resizable: true, Decorations: backend.DecorAuto})
	if err != nil {
		t.Fatal(err)
	}
	st := w.Snapshot()
	// The size asked for is in pixels, the one reported in logical pixels.
	if st.Width != logical(320, st.Scale) || st.Height != logical(200, st.Scale) || st.Decoration != backend.FrameServer || st.Title != "first" {
		t.Fatalf("snapshot after create: %+v", st)
	}
	// Insets are safe-area insets, zero on the desktop: the frame is reported
	// as Decoration (checked above), not as an inset.
	if st.InsetLeft != 0 || st.InsetTop != 0 || st.InsetRight != 0 || st.InsetBottom != 0 {
		t.Errorf("a framed desktop window reports insets: %+v", st)
	}
	w.SetTitle("second")
	w.Resize(400, 250)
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
	w.Resize(900, 900)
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

// A hidden window leaves the screen and stays off it through every call that
// changes its state; Show brings back what was asked for.
func TestHideShow(t *testing.T) {
	r := newRig(t)
	newWindow := func(id event.WindowID, spec backend.WindowSpec) backend.Window {
		spec.ID, spec.Width, spec.Height, spec.Resizable = id, 320, 200, true
		w, err := r.b.NewWindow(spec)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := newWindow(1, backend.WindowSpec{Title: "hide"})
	owned := newWindow(2, backend.WindowSpec{Title: "owned", Role: backend.Dialog, Parent: w})
	hide := func(w backend.Window, on bool) {
		t.Helper()
		if err := w.(backend.Hider).SetVisible(!on); err != nil {
			t.Fatal(err)
		}
	}
	is := func(step string, w backend.Window, visible, maximized, fullscreen bool) {
		t.Helper()
		r.b.Pump(context.Background(), -1)
		st := w.Snapshot()
		if on := w32.IsWindowVisible(hwnd(w)); on != visible || st.Hidden == visible || st.Maximized != maximized || st.Fullscreen != fullscreen {
			t.Errorf("%s: on screen %v, hidden %v, maximized %v, fullscreen %v", step, on, st.Hidden, st.Maximized, st.Fullscreen)
		}
	}
	is("new", w, true, false, false)
	hide(w, true)
	hide(w, true)
	is("hidden", w, false, false, false)
	is("the owned window of a hidden one", owned, true, false, false)
	w.SetTitle("still hidden")
	w.Resize(400, 250)
	if err := w.SetKeepAbove(true); err != nil {
		t.Fatal(err)
	}
	is("changed while hidden", w, false, false, false)
	hide(w, false)
	is("shown", w, true, false, false)
	if st := w.Snapshot(); st.Width != 400 || st.Height != 250 {
		t.Errorf("size after Show: %dx%d", st.Width, st.Height)
	}

	hide(w, true)
	w.Maximize()
	is("maximized while hidden", w, false, true, false)
	hide(w, false)
	is("shown maximized", w, true, true, false)
	hide(w, true)
	is("hidden while maximized", w, false, true, false)
	w.Restore()
	is("restored while hidden", w, false, false, false)
	hide(w, false)
	is("shown restored", w, true, false, false)

	hide(w, true)
	w.SetFullscreen(true)
	is("fullscreen asked while hidden", w, false, false, true)
	hide(w, false)
	is("shown fullscreen", w, true, false, true)
	w.SetFullscreen(false)

	hide(w, true)
	w.ApplyPlacement(placement.Window{Width: 360, Height: 220, State: placement.Maximized})
	is("placed while hidden", w, false, true, false)
	// The foreground may be refused to a test; the window shows all the same.
	_ = w.Activate("")
	is("activated", w, true, true, false)

	w.Close()
	if err := w.(backend.Hider).SetVisible(false); err == nil {
		t.Error("a closed window was hidden")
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
	// The message loop translates the key into its own WM_CHAR (TranslateMessage),
	// which is queued behind whatever is already posted: wait for it before
	// posting more.
	r.pumpUntil(t, func(es []event.Event) bool {
		return slices.ContainsFunc(es, func(e event.Event) bool { _, ok := e.(event.Text); return ok })
	})
	w32.PostMessage(h, w32.WM_CHAR, 0xD83D, 0) // a surrogate pair is one rune
	w32.PostMessage(h, w32.WM_CHAR, 0xDE00, 0)
	w32.PostMessage(h, w32.WM_CHAR, 0x08, 0) // a control code is not text
	w32.PostMessage(h, w32.WM_KEYUP, 'A', 0xC0000000|0x1E<<16|1)
	w32.PostMessage(h, w32.WM_CLOSE, 0, 0)
	r.pumpUntil(t, func(es []event.Event) bool {
		for _, e := range es {
			if _, ok := e.(event.CloseRequested); ok {
				return true
			}
		}
		return false
	})
	// Nothing more may follow: a character delivered twice or late would.
	for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); {
		r.b.Pump(context.Background(), 20*time.Millisecond)
	}
	r.mu.Lock()
	got := append([]event.Event(nil), r.evs...)
	r.mu.Unlock()
	// A pointer resting over the window sends moves of its own among the posted
	// ones. They are told apart by position: only the machine's pointer is
	// where the system says the cursor is, and nothing was posted there.
	real := w32.ScreenToClient(h, w32.GetCursorPos())
	scale := float32(w32.GetDpiForWindow(h)) / 96
	posted := w32.Point{X: 30, Y: 40}
	fromPointer := func(x, y float32) bool {
		at := w32.Point{X: int32(x*scale + 0.5), Y: int32(y*scale + 0.5)}
		return at == real && at != posted
	}
	got = slices.DeleteFunc(got, func(e event.Event) bool {
		switch v := e.(type) {
		case event.PointerMove:
			if fromPointer(v.X, v.Y) {
				t.Logf("left out a move of the machine's pointer, at %d,%d in the window", real.X, real.Y)
				return true
			}
		case event.PointerInside:
			return v.Inside && fromPointer(v.X, v.Y)
		}
		return false
	})
	var kinds []string
	var text string
	for _, e := range got {
		if e.WindowID() != 7 {
			t.Errorf("event %s for window %d", e.Kind(), e.WindowID())
		}
		if k := e.Kind(); k == "focus" || k == "move" || k == "resize" || k == "state-changed" || (k == "pointer-inside" && !e.(event.PointerInside).Inside) {
			continue // the window's own activation and the real pointer are not under test
		}
		kinds = append(kinds, e.Kind())
		switch v := e.(type) {
		case event.Text:
			text += v.Text
		case event.PointerMove:
			if v.X != float32(float64(30)/float64(scale)) || v.Y != float32(float64(40)/float64(scale)) {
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
	// The margins are logical pixels, the size asked for pixels.
	if st.X != int(wa.Left)+pixels(25, st.Scale) || st.Y != int(wa.Top)+pixels(15, st.Scale) ||
		st.Width != logical(300, st.Scale) || st.Height != logical(60, st.Scale) || !st.KeepAbove || st.Decoration != backend.FrameNone {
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
	// The anchor rectangle is in logical pixels: its bottom middle is 25, 30
	// from the parent's corner. The popup is 100 pixels wide and hangs from
	// there, give or take the rounding to whole pixels.
	x, y := 200+25*float64(ps.Scale)-50, 200+30*float64(ps.Scale)
	if math.Abs(float64(ps.X)-x) > 1 || math.Abs(float64(ps.Y)-y) > 1 {
		t.Errorf("popup at %d,%d, want %v,%v (parent at 200,200)", ps.X, ps.Y, x, y)
	}
	if rc, _ := w32.GetClientRect(hwnd(pop)); rc.W() != 100 || rc.H() != 50 {
		t.Errorf("popup client area %dx%d pixels, want 100x50", rc.W(), rc.H())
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
	if err := w.Present(backend.Frame{Pix: make([]byte, 10), Width: 64, Height: 64, Stride: 256}); err == nil {
		t.Error("short buffer accepted")
	}
	if err := w.Present(backend.Frame{Pix: make([]byte, 64*64*4), Width: 64, Height: 64, Stride: 12}); err == nil {
		t.Error("short stride accepted")
	}
	px := make([]byte, 64*64*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = 0, 0, 255, 255 // BGRA red
	}
	if err := w.Present(backend.Frame{Pix: px, Width: 64, Height: 64, Stride: 256, Damage: []placement.Rect{{X: -5, Y: -5, Width: 1000, Height: 1000}}}); err != nil {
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
	f := backend.Frame{Pix: px, Width: 1920, Height: 1080, Stride: 1920 * 4}
	b.ReportAllocs()
	b.SetBytes(int64(len(px)))
	for b.Loop() {
		if err := w.Present(f); err != nil {
			b.Fatal(err)
		}
	}
}

// Hiding and showing the cursor must balance the system's display counter, or
// the cursor stays hidden for every window of the session.
func TestCursorHiddenBalancesTheCounter(t *testing.T) {
	r := newRig(t)
	w, _ := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 200, Resizable: true})
	var base int
	r.b.(*be).do(func() { base = w32.ShowCursor(true); w32.ShowCursor(false) })
	w.SetCursorHidden(true)
	w.SetCursorHidden(true)
	w.SetCursorHidden(false)
	w.SetCursorLocked(true)
	w.Close() // destroying a window must restore the cursor
	var after int
	r.b.(*be).do(func() { after = w32.ShowCursor(true); w32.ShowCursor(false) })
	if after != base {
		t.Errorf("display counter %d after hide, lock and close, was %d", after, base)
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
