package windows

import (
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The machine's settings are only read. A change is played by making what was
// read last differ and sending the window the system's message.
func TestAppearanceFollowsTheMessages(t *testing.T) {
	r := newRig(t)
	b := r.b.(*be)
	var told []appearance.Settings // written on the loop thread, which SendMessage waits for
	now, source := b.WatchAppearance(func(s appearance.Settings) { told = append(told, s) })
	if source == "" || now != readLook().settings() {
		t.Fatalf("settings %+v from %q", now, source)
	}
	w, err := b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		h   uintptr
		msg uint32
	}{{hwnd(w), wmSettingChange}, {b.watcher, wmSettingChange}, {b.watcher, wmThemeChanged}, {hwnd(w), wmColorizationChange}} {
		before := len(told)
		w32.SendMessage(c.h, c.msg, 0, 0)
		b.do(func() {})
		if len(told) != before {
			t.Errorf("message %#x: told of a change when nothing changed", c.msg)
		}
		b.do(func() { b.look.TextScale = 3.9 })
		w32.SendMessage(c.h, c.msg, 0, 0)
		b.do(func() {})
		if len(told) != before+1 || told[len(told)-1] != now {
			t.Errorf("message %#x: told %d times", c.msg, len(told)-before)
		}
	}
}

// The messages are sent to the test's own window; no session ends.
func TestSessionEndingReachesTheProgram(t *testing.T) {
	r := newRig(t)
	var hs []uintptr
	for id := range 2 {
		w, err := r.b.NewWindow(backend.WindowSpec{ID: event.WindowID(id + 1), Width: 200, Height: 100})
		if err != nil {
			t.Fatal(err)
		}
		hs = append(hs, hwnd(w))
	}
	count := func(evs []event.Event) (ending, quit int) {
		for _, e := range evs {
			switch e := e.(type) {
			case event.Lifecycle:
				if e.State == event.SessionEnding {
					ending++
				}
			case event.QuitRequested:
				quit++
			}
		}
		return
	}
	ask := func() {
		for _, h := range hs {
			if w32.SendMessage(h, wmQueryEndSession, 0, 0) != 1 {
				t.Error("the session was refused")
			}
		}
	}
	ask()
	evs := r.pumpUntil(t, func(evs []event.Event) bool { n, _ := count(evs); return n > 0 })
	if n, q := count(evs); n != 1 || q != 0 {
		t.Fatalf("asked: %d notices, %d quits", n, q)
	}
	for _, h := range hs {
		w32.SendMessage(h, wmEndSession, 0, 0) // another program refused
	}
	r.clear()
	ask()
	evs = r.pumpUntil(t, func(evs []event.Event) bool { n, _ := count(evs); return n > 0 })
	if n, _ := count(evs); n != 1 {
		t.Fatalf("asked again: %d notices", n)
	}

	// The answer waits for the program to close.
	r.clear()
	start, answered := time.Now(), make(chan time.Duration, 1)
	go func() {
		w32.SendMessage(hs[0], wmEndSession, 1, 0)
		answered <- time.Since(start)
	}()
	evs = r.pumpUntil(t, func(evs []event.Event) bool { _, q := count(evs); return q > 0 })
	if !slices.ContainsFunc(evs, func(e event.Event) bool { _, ok := e.(event.QuitRequested); return ok }) {
		t.Fatal("no quit request")
	}
	select {
	case d := <-answered:
		t.Fatalf("answered after %v, before the program closed", d)
	case <-time.After(200 * time.Millisecond):
	}
	r.b.Close()
	select {
	case d := <-answered:
		if d >= sessionGrace {
			t.Errorf("answered after %v", d)
		}
	case <-time.After(2 * sessionGrace):
		t.Fatal("never answered")
	}
}

func TestTaskbarStatus(t *testing.T) {
	r := newRig(t)
	w, err := r.b.NewWindow(backend.WindowSpec{ID: 1, Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	tb, ok := w.(backend.TaskbarSetter)
	if !ok {
		t.Fatal("no taskbar")
	}
	for _, state := range []backend.ProgressState{backend.ProgressNormal, backend.ProgressError, backend.ProgressPaused,
		backend.ProgressIndeterminate, backend.ProgressNone} {
		if err := tb.SetProgress(state, 0.5); err != nil {
			t.Errorf("state %d: %v", state, err)
		}
	}
	for _, n := range []int{3, 12, 0} {
		if err := tb.SetBadgeCount(n); err != nil {
			t.Errorf("badge %d: %v", n, err)
		}
	}
	// The shell's notice that it made the button sends the state again.
	b := r.b.(*be)
	if err := tb.SetBadgeCount(4); err != nil {
		t.Fatal(err)
	}
	w32.SendMessage(hwnd(w), b.buttonCreated, 0, 0)
}
