//go:build darwin && !ios && (amd64 || arm64)

package appearance

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// AppKit's notifications belong to the first thread, which TestMain keeps.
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
	mainThread <- func() { defer close(done); ns.Pool(f) }
	<-done
}

// The values are the machine's and are only logged; the change is the test's
// own, announced to this process alone, so that no setting is touched.
func TestMacSettingsAndChange(t *testing.T) {
	if err := ns.Load(); err != nil {
		t.Fatal(err)
	}
	dark := false
	read := func() Settings {
		s := systemSettings()
		if dark {
			s.Scheme, s.ReducedMotion, s.HighContrast = SchemeDark, true, true
		}
		return s
	}
	changes := make(chan Settings, 4)
	var w *Watcher
	var err error
	onMain(func() { w, err = watch(context.Background(), func(s Settings) { changes <- s }, read) })
	if err != nil {
		t.Fatal(err)
	}
	defer onMain(func() { _ = w.Close() })
	first := w.Settings()
	t.Logf("%+v", first)
	if first.Scheme == SchemeNoPreference || !first.HasAccent || !first.HasMouse {
		t.Error("settings", first)
	}
	onMain(func() {
		dark = true
		workspace, _, _ := centers()
		ns.Send(workspace, "postNotificationName:object:",
			ns.Constant("NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification"), 0)
	})
	select {
	case s := <-changes:
		if s.Scheme != SchemeDark || !s.ReducedMotion || !s.HighContrast || s != w.Settings() {
			t.Errorf("changed to %+v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no change reported")
	}
}
