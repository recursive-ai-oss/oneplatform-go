package share

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshare"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/sysinput"
)

// Opens the real share interface and records what happens to it, to the
// keyboard focus and to the window it is over. It judges nothing: it is read by
// a person, who also closes the interface.
//
// ONEPLATFORM_SHEET is "bare", for a window that only pumps messages, or
// "window", for a window of this module. With ONEPLATFORM_SHEET_ESCAPE=1 the
// test presses Escape itself after 8 seconds.
func TestShareSheetObserved(t *testing.T) {
	mode := os.Getenv("ONEPLATFORM_SHEET")
	if mode != "bare" && mode != "window" {
		t.Skip(`set ONEPLATFORM_SHEET to "bare" or "window" on a desktop nobody is using`)
	}
	start := time.Now()
	logf := func(format string, args ...any) {
		t.Logf("%5.1fs "+format, append([]any{time.Since(start).Seconds()}, args...)...)
	}
	var hwnd uintptr
	pump := func() {}
	if mode == "bare" {
		hwnd = bareWindow(t, logf)
	} else {
		app, err := oneplatform.New()
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close()
		w, err := app.NewWindow(oneplatform.WithTitle("share test"), oneplatform.WithSize(800, 600))
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Activate(""); err != nil {
			t.Fatal(err)
		}
		var ok bool
		if hwnd, ok = winshare.Window(); !ok {
			t.Fatal("no window")
		}
		pump = func() {
			app.Poll()
			for e, ok := app.Next(); ok; e, ok = app.Next() {
				if k, is := e.(event.Key); is {
					logf("our window got key %v, down %v", k.Key, k.Down)
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		s, err := Share(ctx, Request{Title: "Share test", Text: "words"})
		done <- fmt.Sprintf("%v, %v", s, err)
	}()
	pressed := os.Getenv("ONEPLATFORM_SHEET_ESCAPE") != "1"
	var sheet uintptr
	last := ""
	for {
		pump()
		front := w32.GetForegroundWindow()
		if w32.ClassName(front) == "ApplicationFrameWindow" {
			sheet = front
		}
		active, focus, _ := w32.ForegroundFocus()
		now := fmt.Sprintf("front %s; active %s; keys go to %s; ours enabled %v, answers %v; sheet visible %v, cloaked %v",
			describe(front, hwnd), describe(active, hwnd), describe(focus, hwnd),
			w32.IsWindowEnabled(hwnd), w32.Answers(hwnd, time.Second),
			sheet != 0 && w32.IsWindowVisible(sheet), sheet != 0 && w32.IsCloaked(sheet))
		if now != last {
			last = now
			logf("%s", now)
		}
		if !pressed && time.Since(start) >= 8*time.Second {
			pressed = true
			in, err := sysinput.Open(ctx)
			if err != nil {
				t.Fatal(err)
			}
			logf("pressing Escape")
			if err := in.KeyPress(ctx, keys.KeyEscape); err != nil {
				t.Error(err)
			}
			in.Close()
		}
		select {
		case a := <-done:
			logf("Share answered %s", a)
			return
		default:
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func describe(h, ours uintptr) string {
	if h == 0 {
		return "none"
	}
	if h == ours {
		return "OUR WINDOW"
	}
	_, pid := w32.WindowThreadProcess(h)
	return fmt.Sprintf("%#x %q of %d", h, w32.ClassName(h), pid)
}

// bareWindow makes a visible window on a thread that only pumps messages, and
// names it as one that can own the share interface.
func bareWindow(t *testing.T, logf func(string, ...any)) uintptr {
	made := make(chan uintptr)
	message := winshare.Message()
	go func() {
		runtime.LockOSThread()
		proc := w32.NewCallback(func(h uintptr, msg uint32, wp, lp uintptr) uintptr {
			switch msg {
			case message:
				winshare.Dispatch(wp)
				return 0
			case w32.WM_KEYDOWN:
				logf("our window got key down, virtual key %#x", wp)
			case w32.WM_ACTIVATE, w32.WM_ACTIVATEAPP, 0x000A: // WM_ENABLE
				logf("our window got message %#x, wParam %#x", msg, wp)
			}
			return w32.DefWindowProc(h, msg, wp, lp)
		})
		name := w32.UTF16("ShareSheetTest")
		class := w32.WndClassEx{WndProc: proc, Instance: w32.ModuleHandle(), Background: 6, ClassName: &name[0]}
		var h uintptr
		_, err := w32.RegisterClassEx(&class)
		if err == nil {
			const visible = 0x10000000 // WS_VISIBLE
			h, err = w32.CreateWindowEx(0, &name[0], &name[0], w32.WS_OVERLAPPEDWINDOW|visible, 100, 80, 800, 600, 0, 0, class.Instance)
		}
		if err != nil {
			t.Error(err)
			close(made)
			return
		}
		w32.SetForegroundWindow(h)
		winshare.Add(h)
		made <- h
		var m w32.Msg
		for w32.GetMessage(&m) {
			w32.TranslateMessage(&m)
			w32.DispatchMessage(&m)
		}
	}()
	h, ok := <-made
	if !ok {
		t.FailNow()
	}
	return h
}
