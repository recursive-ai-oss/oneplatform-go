//go:build darwin && !ios && (amd64 || arm64)

package share_test

import (
	"context"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/share"
)

// AppKit belongs to the first thread, which TestMain keeps.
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

func onMain(f func()) {
	done := make(chan struct{})
	mainThread <- func() { defer close(done); f() }
	<-done
}

// The menu opens over a window of the test's own and is closed again when the
// context ends; nothing is chosen, so nothing is shared.
func TestMacPickerOpensAndCloses(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LIVE_DESKTOP") != "1" {
		t.Skip("opens a window and the share menu; set ONEPLATFORM_LIVE_DESKTOP=1")
	}
	file, err := share.FileFromBytes("note.txt", "text/plain", []byte("a note"))
	if err != nil {
		t.Fatal(err)
	}
	request := share.Request{Text: "A test", URL: "https://example.com/", Files: []share.File{file}}
	onMain(func() {
		app, err := oneplatform.New()
		if err != nil {
			t.Error(err)
			return
		}
		defer app.Close()
		if _, err := app.NewWindow(oneplatform.WithTitle("Share"), oneplatform.WithSize(400, 300)); err != nil {
			t.Error(err)
			return
		}
		if err := app.Poll(); err != nil {
			t.Error(err)
		}
		for range 2 {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			start := time.Now()
			status, err := share.Share(ctx, request)
			cancel()
			t.Log(status, err, time.Since(start))
			if !errors.Is(err, context.DeadlineExceeded) || status != 0 || time.Since(start) > 20*time.Second {
				t.Error("the share menu did not end with the context")
			}
		}
	})
}
