//go:build windows

package winshell

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Records how long a dialog with an owner and its own button label takes to
// appear, and whether it and its owner answer messages while it is open. The
// folder it starts in is the working folder, then an empty one.
func TestDialogOverAnOwner(t *testing.T) {
	if os.Getenv("ONEPLATFORM_DIALOG") != "1" {
		t.Skip("set ONEPLATFORM_DIALOG=1 on a desktop nobody is using")
	}
	owner := pumpingWindow(t)
	wd, _ := os.Getwd()
	for _, dir := range []string{wd, t.TempDir()} {
		entries, _ := os.ReadDir(dir)
		for attempt := range 5 {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			start := time.Now()
			go func() {
				_, err := RunDialog(ctx, DialogSpec{Kind: OpenFile, Title: "Owned", AcceptLabel: "Take it",
					Owner: owner, StartDir: dir, CurrentFilter: -1})
				done <- err
			}()
			var dialog uintptr
			for dialog == 0 && time.Since(start) < 30*time.Second {
				for _, h := range topWindows() {
					if _, pid := w32.WindowThreadProcess(h); int(pid) == os.Getpid() && w32.ClassName(h) == "#32770" && w32.IsWindowVisible(h) {
						dialog = h
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			shown := time.Since(start)
			if dialog == 0 {
				t.Errorf("%d entries, attempt %d: no visible dialog after %v", len(entries), attempt, shown)
			} else {
				// Twice: at once, and when the folder has been listed.
				for _, wait := range []time.Duration{0, 3 * time.Second} {
					time.Sleep(wait)
					asked := time.Now()
					if !w32.Answers(dialog, 10*time.Second) || !w32.Answers(owner, 10*time.Second) {
						t.Errorf("%d entries, attempt %d: no answer", len(entries), attempt)
					}
					t.Logf("%d entries, attempt %d: shown after %v, answered in %v", len(entries), attempt, shown, time.Since(asked))
				}
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("RunDialog = %v", err)
				}
			case <-time.After(time.Minute):
				t.Fatal("the dialog did not close")
			}
		}
	}
}

// pumpingWindow is a visible window on a thread that only pumps messages.
func pumpingWindow(t *testing.T) uintptr {
	made := make(chan uintptr, 1)
	go func() {
		runtime.LockOSThread()
		name := w32.UTF16("OwnerTest")
		class := w32.WndClassEx{WndProc: w32.NewCallback(w32.DefWindowProc), Instance: w32.ModuleHandle(), Background: 6, ClassName: &name[0]}
		var h uintptr
		_, err := w32.RegisterClassEx(&class)
		if err == nil {
			const visible = 0x10000000 // WS_VISIBLE
			h, err = w32.CreateWindowEx(0, &name[0], &name[0], w32.WS_OVERLAPPEDWINDOW|visible, 100, 80, 400, 300, 0, 0, class.Instance)
		}
		if err != nil {
			t.Error(err)
		}
		made <- h
		var m w32.Msg
		for h != 0 && w32.GetMessage(&m) {
			w32.TranslateMessage(&m)
			w32.DispatchMessage(&m)
		}
	}()
	h := <-made
	if h == 0 {
		t.FailNow()
	}
	return h
}
