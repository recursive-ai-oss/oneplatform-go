package oneplatform_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/capture"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/share"
	"recursiveai.org/go/oneplatform/sysinput"
)

// Shows the real share interface over the test's own window, takes a picture of
// it and closes it with Escape. It opens system interface and presses a key, so
// it runs only when ONEPLATFORM_SHARE_UI=1.
func TestShareInterfaceOpensAndIsDismissed(t *testing.T) {
	shareOverAWindow(t, share.Canceled, func(ctx context.Context, t *testing.T, in *sysinput.Sender, _ *oneplatform.Window) {
		if err := in.KeyPress(ctx, keys.KeyEscape); err != nil {
			t.Error(err)
		}
	})
}

// Waits for a person, or whoever drives the screen, to choose a target.
func TestShareInterfaceTargetChosen(t *testing.T) {
	if os.Getenv("ONEPLATFORM_SHARE_CHOOSE") != "1" {
		t.Skip("set ONEPLATFORM_SHARE_CHOOSE=1 and choose a target, such as Notepad, when the interface opens")
	}
	shareOverAWindow(t, share.Completed, nil)
}

// shareOverAWindow shares over a window of its own, takes a picture of the
// interface, does close and expects the status want. What was in front, and
// when, is logged.
func shareOverAWindow(t *testing.T, want share.Status, close func(context.Context, *testing.T, *sysinput.Sender, *oneplatform.Window)) {
	if os.Getenv("ONEPLATFORM_SHARE_UI") != "1" {
		t.Skip("set ONEPLATFORM_SHARE_UI=1 on a desktop nobody is using")
	}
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
	file, err := share.FileFromBytes("note.txt", "text/plain", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	type answer struct {
		status share.Status
		err    error
	}
	done := make(chan answer, 1)
	go func() {
		s, err := share.Share(ctx, share.Request{Title: "Share test", Text: "words", Files: []share.File{file}})
		done <- answer{s, err}
	}()
	start := time.Now()
	acted, after := false, false
	var closed time.Time
	last := ""
	picture := func(name string) {
		x, y := w.Position()
		pw, ph := w.PixelSize()
		if img, err := capture.CaptureRect(ctx, imageRect(x-100, y-100, pw+200, ph+200)); err != nil {
			t.Error(err)
		} else {
			savePicture(t, t.Name()+"-"+name, img)
		}
	}
	for {
		if now := foreground(); now != last {
			last = now
			t.Logf("%6.1fs in front: %s", time.Since(start).Seconds(), now)
		}
		select {
		case a := <-done:
			t.Logf("%6.1fs answered %v, %v", time.Since(start).Seconds(), a.status, a.err)
			if a.err != nil || a.status != want {
				t.Fatalf("status %v, error %v, want %v", a.status, a.err, want)
			}
			if close != nil && !acted {
				t.Fatal("answered before the interface was closed")
			}
			return
		default:
		}
		app.Poll()
		time.Sleep(50 * time.Millisecond)
		if !acted && time.Since(start) >= 4*time.Second {
			acted, closed = true, time.Now()
			picture("open")
			if close != nil {
				in, err := sysinput.Open(ctx)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%6.1fs closing", time.Since(start).Seconds())
				close(ctx, t, in, w)
				in.Close()
			}
		}
		// Whether it did close, should the answer not come.
		if acted && !after && close != nil && time.Since(closed) >= time.Second {
			after = true
			picture("closed")
		}
	}
}

func foreground() string {
	h := w32.GetForegroundWindow()
	_, pid := w32.WindowThreadProcess(h)
	return fmt.Sprintf("%#x class %q process %d (test %d)", h, w32.ClassName(h), pid, os.Getpid())
}
