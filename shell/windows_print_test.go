//go:build windows

package shell

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// A job to a file by the system's PDF printer prints nothing on paper.
func TestWindowsPrintToFile(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PRINT_TO_FILE") != "1" {
		t.Skip("set ONEPLATFORM_PRINT_TO_FILE=1")
	}
	d, err := openWindows()
	if err != nil {
		t.Skip(err)
	}
	defer d.Close()
	job, settings, err := d.openPrinter(context.Background(), PrintSettings{Printer: "Microsoft Print to PDF", Landscape: true,
		PaperWidth: 595.3, PaperHeight: 841.9, Pages: []PageRange{{2, 3}}})
	if err != nil {
		t.Skip(err)
	}
	session := newSession(job, settings)
	defer session.Close()
	got := session.Settings()
	t.Logf("%+v", got)
	if !got.Landscape || got.PaperWidth < 590 || got.PaperWidth > 600 {
		t.Error("settings", got)
	}
	var drawn []int
	out := filepath.Join(t.TempDir(), "printed.pdf")
	r, err := session.Print(context.Background(), PrintDocument{Pages: 5, OutputFile: out, Render: func(i int, dpi float64) (image.Image, error) {
		drawn = append(drawn, i)
		picture := image.NewRGBA(image.Rect(0, 0, int(11.69*dpi), int(8.27*dpi)))
		for x := range picture.Rect.Dx() / 2 {
			picture.Set(x, x%picture.Rect.Dy(), color.Black)
		}
		return picture, nil
	}})
	if err != nil || r != (PrintResult{Pages: 2}) || len(drawn) != 2 || drawn[0] != 1 {
		t.Fatal(r, err, drawn)
	}
	// The spooler finishes the file after the job was handed over.
	var data []byte
	for range 100 {
		if data, err = os.ReadFile(out); err == nil && bytes.Contains(data, []byte("%%EOF")) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatal("no PDF was written", err, len(data))
	}
	t.Log("wrote", len(data), "bytes")
}

// ownWindow is a visible window with its own message loop, to be a parent.
func ownWindow(t *testing.T) uintptr {
	t.Helper()
	made := make(chan uintptr)
	proc := w32.NewCallback(w32.DefWindowProc)
	go func() {
		runtime.LockOSThread() // never unlocked: the window goes with the thread
		class := w32.UTF16("print-test-parent")
		_, _ = w32.RegisterClassEx(&w32.WndClassEx{WndProc: proc, Instance: w32.ModuleHandle(), ClassName: &class[0]})
		h, err := w32.CreateWindowEx(0, &class[0], &class[0], w32.WS_OVERLAPPEDWINDOW|w32.WS_VISIBLE, 10, 10, 1200, 700, 0, 0, w32.ModuleHandle())
		if err != nil {
			t.Log(err)
		}
		made <- h
		var m w32.Msg
		for h != 0 && w32.GetMessage(&m) {
			w32.DispatchMessage(&m)
		}
	}()
	h := <-made
	if h == 0 {
		t.Skip("no window can be made here")
	}
	t.Cleanup(func() { w32.PostMessage(h, w32.WM_CLOSE, 0, 0) })
	return h
}

// takesClicks reports whether the pointer would reach the window at one of its
// corners at least: a disabled or covered window gets none.
func takesClicks(h uintptr) bool {
	r, _ := w32.GetClientRect(h)
	for _, p := range []w32.Point{{X: 8, Y: 8}, {X: r.Right - 8, Y: 8}, {X: 8, Y: r.Bottom - 8}, {X: r.Right - 8, Y: r.Bottom - 8}} {
		if w32.WindowFromPoint(w32.ClientToScreen(h, p)) == h {
			return true
		}
	}
	return false
}

// The window is disabled for the dialog and given back once and for good.
func TestWindowsPrintModal(t *testing.T) {
	h := ownWindow(t)
	m := &modal{window: h}
	m.hold()
	if w32.IsWindowEnabled(h) {
		t.Fatal("not held")
	}
	if !m.release() || !w32.IsWindowEnabled(h) {
		t.Fatal("not given back")
	}
	if m.hold(); !w32.IsWindowEnabled(h) {
		t.Error("held after its release")
	}
	// A window someone else disabled stays so.
	w32.EnableWindow(h, false)
	other := &modal{window: h}
	other.hold()
	if other.release() || w32.IsWindowEnabled(h) {
		t.Error("a window disabled elsewhere was enabled")
	}
}

// The dialog opens and ending the context makes the call return with the
// parent taking input, whether or not the dialog could be closed. Nothing is
// printed.
func TestWindowsPrintDialogEnds(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PRINT_DIALOG_TEST") != "1" {
		t.Skip("opens the print dialog; set ONEPLATFORM_PRINT_DIALOG_TEST=1")
	}
	d, err := openWindows()
	if err != nil {
		t.Skip(err)
	}
	defer d.Close()
	h := ownWindow(t)
	w32.SetForegroundWindow(h)
	time.Sleep(500 * time.Millisecond)
	if !takesClicks(h) {
		t.Fatal("the parent window is covered before the dialog opens")
	}
	for _, parent := range []string{"win32:" + strconv.FormatUint(uint64(h), 16), ""} {
		const open = 8 * time.Second
		ctx, cancel := context.WithTimeout(context.Background(), open)
		during := make(chan bool, 1)
		time.AfterFunc(open-time.Second, func() { during <- w32.IsWindowEnabled(h) })
		start := time.Now()
		_, _, err := d.printDialog(ctx, PrintDialog{Title: "test", Pages: 3, Parent: ParentFunc(func() string { return parent }), Settings: PrintSettings{Copies: 2}})
		cancel()
		took := time.Since(start)
		t.Logf("parent %q: %v after %v", parent, err, took)
		if !errors.Is(err, context.DeadlineExceeded) || took > open+printDialogCloses+3*time.Second {
			t.Fatal(err, took)
		}
		if enabled := <-during; enabled != (parent == "") {
			t.Errorf("parent %q: enabled %v while the dialog was open", parent, enabled)
		}
		// At once, and after the dialog had time to act again.
		for _, wait := range []time.Duration{0, 3 * time.Second} {
			time.Sleep(wait)
			if !w32.IsWindowEnabled(h) || !takesClicks(h) {
				t.Errorf("parent %q, %v later: enabled %v, takes clicks %v", parent, wait, w32.IsWindowEnabled(h), takesClicks(h))
			}
		}
	}
}
