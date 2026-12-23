//go:build linux && !android

package oneplatform

import (
	"context"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/testbus"
)

// asX11 lets a headless backend stand where the session is watched.
type asX11 struct{ backend.Backend }

func (asX11) Kind() backend.Kind { return backend.X11 }

// endingsFor runs the watch against a stand-in logind and counts the
// SessionEnding events that the PrepareForShutdown signals sent bring.
func endingsFor(t *testing.T, signals []bool, options ...Option) int {
	addr := testbus.Start(t)
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", addr)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	logind, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer logind.Close()
	if _, err := logind.RequestName(ctx, "org.freedesktop.login1", 0); err != nil {
		t.Fatal(err)
	}
	app, err := New(append([]Option{WithBackend(BackendHeadless)}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.be = asX11{app.be}
	stop := watchSession(app)
	// The subscription is made on a goroutine of the watch.
	defer stop()
	time.Sleep(300 * time.Millisecond)
	for _, starting := range signals {
		if err := logind.EmitSignal(ctx, "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "PrepareForShutdown", starting); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	until, done := context.WithTimeout(ctx, 500*time.Millisecond)
	defer done()
	for until.Err() == nil {
		_ = app.Wait(until)
		for ev, ok := app.Next(); ok; ev, ok = app.Next() {
			if l, ok := ev.(event.Lifecycle); ok && l.State == event.SessionEnding {
				n++
			}
		}
	}
	return n
}

func TestSessionEndingFromLogind(t *testing.T) {
	// false is logind taking the announcement back: nothing to report.
	if n := endingsFor(t, []bool{false, true}); n != 1 {
		t.Errorf("%d SessionEnding events, want 1", n)
	}
}

func TestSessionWatchCanBeTurnedOff(t *testing.T) {
	off := WithEnv(func(name string) string {
		if name == "ONEPLATFORM_NO_SESSION_WATCH" {
			return "1"
		}
		return ""
	})
	if n := endingsFor(t, []bool{true}, off); n != 0 {
		t.Errorf("%d SessionEnding events with the watch off", n)
	}
}
