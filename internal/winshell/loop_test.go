//go:build windows

package winshell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"recursiveai.org/go/oneplatform/internal/winmenu"
	"strconv"
	"sync"
	"testing"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// A chord can be held by one owner at a time, and releasing it gives it back.
func TestHotkeyBindUnbind(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	defer l.Close()
	c := Chord{Mods: w32.MOD_CONTROL | w32.MOD_ALT | w32.MOD_SHIFT, VK: 0x86} // Ctrl+Alt+Shift+F23
	h, err := l.BindHotkey("a", c, func(Event) {})
	if err != nil {
		t.Fatalf("first bind: %v", err)
	}
	if _, err := l.BindHotkey("b", c, func(Event) {}); !errors.Is(err, ErrInUse) {
		t.Fatalf("second bind = %v, want ErrInUse", err)
	}
	l.UnbindHotkey(h)
	h, err = l.BindHotkey("c", c, func(Event) {})
	if err != nil {
		t.Fatalf("bind after unbind: %v", err)
	}
	l.UnbindHotkey(h)
}

// Close from any goroutine, twice, and calls after it fail cleanly.
func TestLoopClose(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	l.Close()
	l.Close()
	if _, err := l.BindHotkey("x", Chord{VK: 0x86}, func(Event) {}); !errors.Is(err, ErrClosed) {
		t.Fatalf("bind on a closed loop = %v, want ErrClosed", err)
	}
}

// An icon added to the notification area has bounds.
func TestTrayBounds(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	defer l.Close()
	tr, err := l.AddTray(TrayOptions{Tooltip: "OnePlatform test"}, func(Event) {})
	if err != nil {
		t.Skipf("no notification area: %v", err)
	}
	defer tr.Close()
	if r, ok := tr.Bounds(); !ok {
		t.Errorf("no bounds for the icon")
	} else {
		t.Logf("bounds %+v", r)
	}
}

func TestTrayClicks(t *testing.T) {
	l, err := New()
	if err != nil {
		t.Skipf("no window station: %v", err)
	}
	defer l.Close()
	var mu sync.Mutex
	var seen []string
	traceTray = func(ev, id uint32, wp uintptr) {
		mu.Lock()
		seen = append(seen, fmt.Sprintf("ev=%#x id=%d wp=%#x", ev, id, wp))
		mu.Unlock()
	}
	defer func() { traceTray = nil }()
	tr, err := l.AddTray(TrayOptions{Tooltip: "OnePlatform click test"}, func(Event) {})
	if err != nil {
		t.Skipf("no notification area: %v", err)
	}
	defer tr.Close()
	r, ok := tr.Bounds()
	if !ok {
		t.Skip("no bounds")
	}
	x, y := int(r.Left+r.Right)/2, int(r.Top+r.Bottom)/2
	vx, vy, vw, vh := w32.GetSystemMetrics(76), w32.GetSystemMetrics(77), w32.GetSystemMetrics(78), w32.GetSystemMetrics(79)
	w32.SendInput([]w32.Input{w32.MouseInput(int32(((x-vx)*65536+vw-1)/vw), int32(((y-vy)*65536+vh-1)/vh), 0, w32.MOUSEEVENTF_MOVE|w32.MOUSEEVENTF_ABSOLUTE|w32.MOUSEEVENTF_VIRTUALDESK)})
	time.Sleep(300 * time.Millisecond)
	w32.SendInput([]w32.Input{w32.MouseInput(0, 0, 0, w32.MOUSEEVENTF_LEFTDOWN), w32.MouseInput(0, 0, 0, w32.MOUSEEVENTF_LEFTUP)})
	time.Sleep(800 * time.Millisecond)
	mu.Lock()
	t.Logf("callbacks at %d,%d: %v", x, y, seen)
	mu.Unlock()
}

// TestTrayHold keeps an icon for a while and logs every callback; a person or
// a script clicks it meanwhile. Set ONEPLATFORM_HOLD to the seconds to wait.
func TestTrayHold(t *testing.T) {
	secs, _ := strconv.Atoi(os.Getenv("ONEPLATFORM_HOLD"))
	if secs == 0 {
		t.Skip("set ONEPLATFORM_HOLD")
	}
	l, err := New()
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	traceTray = func(ev, id uint32, wp uintptr) { fmt.Printf("callback ev=%#x id=%d wp=%#x\n", ev, id, wp) }
	defer func() { traceTray = nil }()
	tr, err := l.AddTray(TrayOptions{Tooltip: "KitHold", Menu: []winmenu.Item{{ID: "one", Label: "One"}}}, func(e Event) { fmt.Printf("event %+v\n", e) })
	if err != nil {
		t.Skip(err)
	}
	defer tr.Close()
	time.Sleep(time.Duration(secs) * time.Second)
}

// A dialog opens, is visible while open and closes when its context ends.
func TestDialogOpensAndCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	seen := make(chan string, 1)
	go func() {
		time.Sleep(2 * time.Second)
		out := ""
		for _, h := range topWindows() {
			if w32.ClassName(h) == "#32770" {
				out += fmt.Sprintf("[%#x vis=%v] ", h, w32.IsWindowVisible(h))
			}
		}
		seen <- out
	}()
	err := cancelledDialog(t, ctx)
	t.Logf("dialogs at 2s: %s; result: %v", <-seen, err)
}

// The context can end before the dialog has a window to close.
func TestDialogCancelledBeforeItAppears(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	cancelledDialog(t, ctx)
}

// cancelledDialog runs an open dialog under ctx and requires it to end with
// ctx's error. The limit is only there to fail rather than hang.
func cancelledDialog(t *testing.T, ctx context.Context) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := RunDialog(ctx, DialogSpec{Kind: OpenFile, Title: "Probe", CurrentFilter: -1})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("RunDialog = %v, want the context's error", err)
		}
		return err
	case <-time.After(time.Minute):
		t.Fatal("the dialog did not close")
		return nil
	}
}

func topWindows() []uintptr {
	var out []uintptr
	w32.EnumWindows(func(h uintptr) bool { out = append(out, h); return true })
	return out
}
