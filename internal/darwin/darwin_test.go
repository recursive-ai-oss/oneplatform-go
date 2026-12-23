//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// AppKit calls must come from the first thread, and tests run on others, so
// TestMain keeps the main goroutine there and runs submitted functions.
var mainThread = make(chan func())

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainThread:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

// A failing helper must not end the main goroutine, which serves every test,
// so f reports with t.Error and panics where it cannot go on.
func onMain(f func()) {
	done := make(chan struct{})
	mainThread <- func() { defer close(done); f() }
	<-done
}

func TestGeometry(t *testing.T) {
	scr := ns.Rect{W: 1000, H: 800}
	o := &backend.OverlaySpec{Anchors: 1 | 4 | 8, MarginTop: 10, MarginLeft: 20, MarginRight: 30}
	if r := overlayRect(o, scr, ns.Rect{W: 100, H: 50}); r != (ns.Rect{X: 20, Y: 740, W: 950, H: 50}) {
		t.Errorf("overlay %+v", r)
	}
	if r := toDesktop(ns.Rect{X: 10, Y: 100, W: 200, H: 300}, 800); r != (placement.Rect{X: 10, Y: 400, Width: 200, Height: 300}) {
		t.Errorf("desktop %+v", r)
	}
}

// The screens are listed with the primary first, at the desktop's origin.
func TestDisplays(t *testing.T) {
	desktop(t)
	var ds []backend.Display
	onMain(func() {
		b, _ := start(t)
		defer b.Close()
		ds = b.Displays()
	})
	if len(ds) == 0 || !ds[0].Primary || ds[0].Bounds.X != 0 || ds[0].Bounds.Y != 0 {
		t.Fatalf("displays %+v", ds)
	}
	for i, d := range ds {
		if d.Name == "" || d.Scale < 1 || d.Primary != (i == 0) || d.WorkArea.Width <= 0 || d.WorkArea.Intersect(d.Bounds) != d.WorkArea {
			t.Errorf("display %d: %+v", i, d)
		}
	}
}

// The screen notification, sent to the delegate by hand, reports a change once
// and nothing when the screens are as they were.
func TestDisplaysChanged(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		tell := func() int {
			ns.Send(appDel, "applicationDidChangeScreenParameters:", 0)
			pump(t, b, 100*time.Millisecond)
			n := 0
			for _, e := range r.events {
				if _, ok := e.(event.DisplaysChanged); ok {
					n++
				}
			}
			return n
		}
		if n := tell(); n != 0 {
			t.Errorf("%d events with nothing changed", n)
		}
		b.seen = backend.DisplayWatch{}
		tell()
		if n := tell(); n != 1 {
			t.Errorf("%d events for one change", n)
		}
	})
}

func TestModifierSides(t *testing.T) {
	for _, c := range []struct {
		key   keys.Key
		flags uint
		down  bool
	}{
		{keys.KeyLeftShift, 1<<17 | 0x02, true},
		{keys.KeyLeftShift, 1<<17 | 0x04, false}, // the right one is still held
		{keys.KeyRightShift, 1<<17 | 0x04, true},
		{keys.KeyLeftMeta, 1 << 20, true}, // no device bits
		{keys.KeyLeftMeta, 0, false},
	} {
		if got := modifierDown(c.key, c.flags); got != c.down {
			t.Errorf("%v %#x: down %v", c.key, c.flags, got)
		}
	}
}

// desktop skips tests that put windows on the screen unless asked for.
func desktop(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LIVE_DESKTOP") != "1" {
		t.Skip("opens windows; set ONEPLATFORM_LIVE_DESKTOP=1")
	}
}

type recorder struct{ events []event.Event }

func (r *recorder) has(want event.Event) bool { return slices.Contains(r.events, want) }

func start(t *testing.T) (*be, *recorder) {
	r := &recorder{}
	b, err := newBackend(backend.Config{
		Getenv: func(k string) string {
			if k == "ONEPLATFORM_PASTEBOARD" {
				return "org.recursiveai.oneplatform.test"
			}
			return os.Getenv(k)
		},
		Sink: func(e event.Event) { r.events = append(r.events, e) }})
	if err != nil {
		panic(err)
	}
	return b.(*be), r
}

func pump(t *testing.T, b *be, d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		if err := b.Pump(context.Background(), time.Until(end)); err != nil {
			panic(err)
		}
	}
}

func keyEvent(w *win, down bool, code uint16, chars string) ns.ID {
	typ := uintptr(10)
	if !down {
		typ = 11
	}
	s := ns.String(chars)
	// The BOOL isARepeat and the unsigned short keyCode: Apple's arm64
	// convention packs them into one stack slot, x86-64 gives each its own.
	args := []uintptr{typ, 0, ns.Send(w.win, "windowNumber"), 0, s, s, uintptr(code) << 16}
	if runtime.GOARCH == "amd64" {
		args = append(args[:6], 0, uintptr(code))
	}
	return ns.SendF(ns.Class("NSEvent"), "keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:",
		args, 0, 0, 0)
}

func TestWindowInputAndText(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "Test 日本", Width: 400, Height: 300, Resizable: true})
		if err != nil {
			panic(err)
		}
		w := bw.(*win)
		pump(t, b, 300*time.Millisecond)
		st := w.Snapshot()
		if st.Title != "Test 日本" || st.Width != 400 || st.Height != 300 || st.Decoration != backend.FrameServer {
			t.Errorf("state %+v", st)
		}
		if !ns.Bool(ns.ID(w.Native().Window), "isKindOfClass:", ns.Class("CAMetalLayer")) {
			t.Error("the native handle is not a CAMetalLayer")
		}
		if err := w.Present(backend.Frame{Pix: make([]byte, 400*300*4), Width: 400, Height: 300}); err != nil {
			t.Error(err)
		}
		if w.Present(backend.Frame{Pix: make([]byte, 4), Width: 400, Height: 300}) == nil {
			t.Error("a short frame was accepted")
		}

		// Keys, without and with text input.
		for _, active := range []bool{false, true} {
			w.SetTextInput(backend.TextInput{Active: active, Area: placement.Rect{X: 10, Y: 20, Width: 2, Height: 16}})
			r.events = nil
			ns.Pool(func() {
				ns.Send(w.win, "sendEvent:", keyEvent(w, true, 0, "a"))
				ns.Send(w.win, "sendEvent:", keyEvent(w, false, 0, "a"))
			})
			pump(t, b, 100*time.Millisecond)
			tg := event.Target{Window: 1}
			want := []event.Event{event.Key{Target: tg, Key: keys.KeyA, Down: true}, event.Text{Target: tg, Text: "a"}, event.Key{Target: tg, Key: keys.KeyA}}
			var got []event.Event
			for _, e := range r.events {
				if k := e.Kind(); k == "key" || k == "text" {
					got = append(got, e)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("text input %v: %+v", active, got)
			}
		}

		// A composition, through the NSTextInputClient methods.
		r.events = nil
		tg := event.Target{Window: 1}
		ns.Pool(func() {
			marked := []uintptr{ns.String("かな"), 1, 1, ns.NotFound, 0}
			if runtime.GOARCH == "amd64" {
				// The second range does not fit the one register left, so it goes
				// to the stack whole.
				marked = slices.Insert(marked, 3, 0)
			}
			ns.Send(w.view, "setMarkedText:selectedRange:replacementRange:", marked...)
			if !ns.Bool(w.view, "hasMarkedText") || ns.GetRange(w.view, "markedRange") != (ns.Range{Length: 2}) {
				t.Error("marked state")
			}
			caret := ns.GetRect(w.view, "firstRectForCharacterRange:actualRange:", 0, 1, 0)
			c := w.contentRect()
			if caret != (ns.Rect{X: c.X + 10, Y: c.Y + c.H - 36, W: 2, H: 16}) {
				t.Errorf("caret %+v in %+v", caret, c)
			}
			ns.Send(w.view, "insertText:replacementRange:", ns.String("仮名"), ns.NotFound, 0)
		})
		pump(t, b, 50*time.Millisecond)
		for _, e := range []event.Event{
			event.Composition{Target: tg, Text: "かな", CursorStart: 1, CursorEnd: 2},
			event.Composition{Target: tg, CursorStart: -1, CursorEnd: -1},
			event.Text{Target: tg, Text: "仮名"},
		} {
			if !r.has(e) {
				t.Errorf("missing %+v in %+v", e, r.events)
			}
		}
	})
}

func TestWindowChanges(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 7, Title: "Changes", Width: 400, Height: 300, Resizable: true})
		if err != nil {
			panic(err)
		}
		pump(t, b, 300*time.Millisecond)
		tg := event.Target{Window: 7}
		bw.Resize(520, 340)
		bw.SetSizeLimits(0, 0, 500, 320)
		if err := bw.MoveTo(100, 120); err != nil {
			panic(err)
		}
		pump(t, b, 200*time.Millisecond)
		if st := bw.Snapshot(); st.Width != 500 || st.Height != 320 || st.X != 100 || st.Y != 120 {
			t.Errorf("state %+v", st)
		}
		if !r.has(event.Resize{Target: tg, Width: 520, Height: 340}) || !r.has(event.Move{Target: tg, X: 100, Y: 120}) {
			t.Errorf("events %+v", r.events)
		}

		popup, err := b.NewWindow(backend.WindowSpec{ID: 8, Role: backend.Popup, Parent: bw, Width: 100, Height: 50,
			Popup: &backend.PopupSpec{Anchor: placement.Rect{X: 10, Y: 10, Width: 20, Height: 20}, AnchorEdge: placement.BottomLeft, Gravity: placement.BottomRight}})
		if err != nil {
			panic(err)
		}
		if st := popup.Snapshot(); st.PosInParentX != 10 || st.PosInParentY != 30 || st.Focused {
			t.Errorf("popup %+v", st)
		}
		if popup.Activate("") == nil {
			t.Error("a popup was activated")
		}

		// A wake before the wait is remembered; one during it ends it.
		for _, before := range []bool{true, false} {
			pump(t, b, 100*time.Millisecond)
			if before {
				b.Wake()
			} else {
				time.AfterFunc(100*time.Millisecond, b.Wake)
			}
			t0 := time.Now()
			if err := b.Pump(context.Background(), 5*time.Second); err != nil {
				panic(err)
			}
			if d := time.Since(t0); d > time.Second {
				t.Errorf("wake (before %v) took %v", before, d)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if err := b.Pump(ctx, 5*time.Second); err != context.DeadlineExceeded && err != nil {
			t.Error(err)
		}

		// A close asked for while Pump waits, with no AppKit event to end the
		// wait (a timer here, accessibility on a desktop), is delivered at once.
		w := bw.(*win)
		ns.SendF(w.win, "performSelector:withObject:afterDelay:", []uintptr{ns.Sel("performClose:"), 0}, 0.2)
		t0 := time.Now()
		if err := b.Pump(context.Background(), 5*time.Second); err != nil {
			t.Error(err)
		}
		if d := time.Since(t0); d > 2*time.Second || !r.has(event.CloseRequested{Target: tg}) {
			t.Errorf("close request after %v: %+v", d, r.events)
		}

		bw.Close()
		bw.Close()
		if !popup.Snapshot().Closed || len(b.wins) != 0 || len(owners) != 0 {
			t.Errorf("after close: %d windows, %d owners", len(b.wins), len(owners))
		}
	})
}

func TestPasteboard(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, _ := start(t)
		defer b.Close()
		c := b.Clipboard()
		text := "Zoë ≠ 日本語 😀\nline two\n\ttabbed"
		if got, err := func() (string, error) { c.SetText(0, text); return c.GetText(0) }(); got != text || err != nil {
			t.Errorf("text %q %v", got, err)
		}
		if !c.SetText(0, strings.Repeat("y", 4<<20)) {
			t.Error("4 MiB refused")
		}
		if got, _ := c.GetText(0); len(got) != 4<<20 {
			t.Errorf("4 MiB came back as %d", len(got))
		}
		d := c.(backend.DataClipboard)
		items := map[string][]byte{"image/png": []byte("\x89PNG\r\n\x1a\nnot really"), "text/html": []byte("<b>x</b>"),
			"application/x-test": {0, 1, 2}, "text/uri-list": []byte("# two files\r\nfile:///tmp/a%20b\r\nfile:///tmp/c\r\n")}
		if !d.SetData(0, items) {
			t.Error("SetData refused")
		}
		for mime, want := range items {
			if mime == "text/uri-list" {
				want = []byte("file:///tmp/a%20b\r\nfile:///tmp/c\r\n")
			}
			if got, err := d.GetData(0, mime); string(got) != string(want) || err != nil {
				t.Errorf("%s: %q %v", mime, got, err)
			}
		}
		offered, _ := c.Offered(0)
		for mime := range items {
			if !slices.Contains(offered, mime) {
				t.Errorf("%s not offered in %v", mime, offered)
			}
		}
		if got, err := d.GetData(0, "audio/none"); got != nil || err != nil {
			t.Errorf("absent: %v %v", got, err)
		}
		if c.Supports(1) || c.SetText(1, "x") {
			t.Error("there is no primary selection")
		}
	})
}

func TestDockTile(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, _ := start(t)
		defer b.Close()
		nw, err := b.NewWindow(backend.WindowSpec{Title: "Dock", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		w := nw.(*win)
		check := func(badge string, value float64, view bool) {
			ns.Pool(func() {
				if got, _ := ns.GoString(ns.Send(dockTile(), "badgeLabel"), 100); got != badge {
					t.Errorf("badge %q, want %q", got, badge)
				}
				v := ns.Send(dockTile(), "contentView")
				if (v != 0) != view {
					t.Errorf("content view %v, want %v", v != 0, view)
				}
				// The image view has a subview of its own; the bar was added last.
				if view && ns.Float(ns.Send(ns.Send(v, "subviews"), "lastObject"), "doubleValue") != value {
					t.Errorf("bar is not at %v", value)
				}
			})
		}
		if err := errors.Join(w.SetBadgeCount(7), w.SetProgress(backend.ProgressNormal, 0.4)); err != nil {
			t.Error(err)
		}
		check("7", 0.4, true)
		if err := errors.Join(w.SetProgress(backend.ProgressIndeterminate, 0), w.SetProgress(backend.ProgressNone, 0), w.SetBadgeCount(0)); err != nil {
			t.Error(err)
		}
		check("", 0, false)
	})
}

// A hidden window leaves the screen and comes back, an owned one to its owner,
// and a reopen while none is on screen is reported as such.
func TestHideShowAndReopen(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "Owner", Width: 300, Height: 200})
		if err != nil {
			panic(err)
		}
		bd, err := b.NewWindow(backend.WindowSpec{ID: 2, Role: backend.Dialog, Parent: bw, Title: "Owned", Width: 200, Height: 100})
		if err != nil {
			panic(err)
		}
		check := func(w *win, on bool) {
			t.Helper()
			pump(t, b, 500*time.Millisecond)
			if ns.Bool(w.win, "isVisible") != on || w.Snapshot().Hidden == on {
				t.Errorf("%s: visible %t, hidden %t, want visible %t", w.title, ns.Bool(w.win, "isVisible"), w.Snapshot().Hidden, on)
			}
		}
		owner, owned := bw.(*win), bd.(*win)
		for _, w := range []*win{owned, owner} {
			if err := w.SetVisible(false); err != nil {
				t.Error(err)
			}
			check(w, false)
		}
		r.events = nil
		ns.Send(appDel, "applicationShouldHandleReopen:hasVisibleWindows:", b.app, 0)
		pump(t, b, 200*time.Millisecond)
		if !r.has(event.AppReopened{}) {
			t.Errorf("no reopen among %v", r.events)
		}
		for _, w := range []*win{owner, owned} {
			if err := w.SetVisible(true); err != nil {
				t.Error(err)
			}
			check(w, true)
		}
		if ns.Send(owned.win, "parentWindow") != owner.win {
			t.Error("the owned window lost its owner")
		}
	})
}

// The content view's gesture methods, called with an object that answers as an
// NSEvent does, and the power-off notification, posted to this process alone:
// nothing is touched and nobody logs out.
func TestGesturesAndSessionEnding(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "Gestures", Width: 300, Height: 200})
		if err != nil {
			panic(err)
		}
		w := bw.(*win)
		var phase uintptr
		var magnification, dx float64
		var rotation float32
		number := func(sel, types string, v func() float64) ns.Method {
			return ns.Method{Sel: sel, Types: types, Do: func(c *ns.Call) { c.ReturnPoint(ns.Point{X: v()}) }}
		}
		if _, err := ns.NewClass("OnePlatformTestGesture", "NSObject", nil, []ns.Method{
			{Sel: "phase", Types: "Q@:", Do: func(c *ns.Call) { c.Return(phase) }},
			{Sel: "modifierFlags", Types: "Q@:", Do: func(c *ns.Call) { c.Return(0) }},
			{Sel: "locationInWindow", Types: encPoint + "@:", Do: func(c *ns.Call) { c.ReturnPoint(ns.Point{X: 10, Y: 180}) }},
			number("magnification", "d@:", func() float64 { return magnification }),
			// A float comes back in the low half of the register.
			number("rotation", "f@:", func() float64 { return math.Float64frombits(uint64(math.Float32bits(rotation))) }),
			number("deltaX", "d@:", func() float64 { return dx }),
			number("deltaY", "d@:", func() float64 { return 0 }),
		}); err != nil {
			panic(err)
		}
		fake := ns.New("OnePlatformTestGesture")
		defer ns.Release(fake)
		pump(t, b, 300*time.Millisecond)
		r.events = nil
		send := func(sel string, p uintptr) {
			phase = p
			ns.Send(w.view, sel, fake)
		}
		send("magnifyWithEvent:", 1)
		magnification = 0.5
		send("magnifyWithEvent:", 4)
		magnification = 0
		send("rotateWithEvent:", 1)
		rotation = -15
		send("rotateWithEvent:", 4)
		rotation = 0
		send("rotateWithEvent:", 8)
		send("magnifyWithEvent:", 8)
		dx = 1
		send("swipeWithEvent:", 0)
		send("smartMagnifyWithEvent:", 0)
		center := ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter")
		ns.Send(center, "postNotificationName:object:", ns.Constant("NSWorkspaceWillPowerOffNotification"), 0)
		pump(t, b, 200*time.Millisecond)
		var got []string
		var last event.Pinch
		for _, e := range r.events {
			switch e := e.(type) {
			case event.Pinch:
				last = e
				got = append(got, fmt.Sprintf("pinch %d %g %g", e.Phase, e.Scale, e.Rotation))
			case event.Swipe:
				got = append(got, fmt.Sprintf("swipe %g %g", e.DX, e.DY))
			case event.SmartMagnify:
				got = append(got, "smart-magnify")
			case event.Lifecycle:
				if e.State == event.SessionEnding {
					got = append(got, "session-ending")
				}
			}
		}
		want := []string{"pinch 0 1 0", "pinch 1 1.5 0", "pinch 1 1.5 15", "pinch 2 1.5 15", "swipe -1 0", "smart-magnify", "session-ending"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q\nwant %q", got, want)
		}
		if last.X != 10 || last.Y != 20 {
			t.Errorf("at %g,%g", last.X, last.Y)
		}
	})
}

// The program is let run while a menu is tracked, and can close it from there.
func TestMenuLoopHandlerClosesAMenu(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "Menu", Width: 300, Height: 200})
		if err != nil {
			panic(err)
		}
		w := bw.(*win)
		pump(t, b, 300*time.Millisecond)
		r.events = nil
		turns := 0
		b.SetMenuLoopHandler(func() {
			if turns++; turns == 5 {
				w.EndContextMenu("b")
			}
		})
		if err := w.ShowContextMenu([]menu.Item{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}, 20, 20); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		pump(t, b, 2*time.Second)
		if turns < 5 || !r.has(event.ContextMenuClosed{Target: w.target(), ID: "b"}) {
			t.Errorf("%d turns in %v, events %v", turns, time.Since(start), r.events)
		}
	})
}

// A transparent window draws what is behind it through.
func TestTransparentWindow(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, _ := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "Glass", Width: 200, Height: 100, Transparent: true,
			Decorations: backend.DecorNone})
		if err != nil {
			panic(err)
		}
		w := bw.(*win)
		pix := make([]byte, 200*100*4)
		for i := 3; i < len(pix); i += 4 {
			pix[i] = 128
		}
		if err := w.Present(backend.Frame{Pix: pix, Width: 200, Height: 100}); err != nil {
			t.Error(err)
		}
		pump(t, b, 300*time.Millisecond)
		if !w.Snapshot().Transparent || ns.Bool(w.win, "isOpaque") || ns.Bool(w.layer, "isOpaque") {
			t.Error("the window or its layer is opaque")
		}
		if a := ns.Float(ns.Send(w.win, "backgroundColor"), "alphaComponent"); a != 0 {
			t.Error("background alpha", a)
		}
		// kCGImageAlphaPremultipliedFirst.
		if info := ns.Func("CGImageGetAlphaInfo", []uintptr{uintptr(ns.Send(w.pixels, "contents"))}); info != 2 {
			t.Error("the picture's alpha is", info)
		}
	})
}
