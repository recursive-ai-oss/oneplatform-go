//go:build linux && !android

package oneplatform

import (
	"context"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// watchSession reports the machine shutting down or the user logging out, from
// logind's PrepareForShutdown, as [event.Lifecycle] with [event.SessionEnding].
// No inhibitor lock is taken. ONEPLATFORM_NO_SESSION_WATCH=1 turns it off.
func watchSession(a *App) (stop func()) {
	if k := a.be.Kind(); k != backend.X11 && k != backend.Wayland || a.cfg.env("ONEPLATFORM_NO_SESSION_WATCH") == "1" {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan *dbus.Conn, 1)
	go func() {
		defer cancel()
		c, err := dbus.DialSystem(ctx)
		if err != nil {
			done <- nil
			return
		}
		_, _ = c.Subscribe(ctx, dbus.MatchRule{Sender: "org.freedesktop.login1", Interface: "org.freedesktop.login1.Manager",
			Member: "PrepareForShutdown", Path: "/org/freedesktop/login1"}, func(m *dbus.Message) {
			var starting bool
			if m.Store(&starting) != nil || !starting {
				return
			}
			a.Post(func() { a.deliver(event.Lifecycle{State: event.SessionEnding}) })
		})
		done <- c
	}()
	return func() {
		cancel()
		if c := <-done; c != nil {
			c.Close()
		}
	}
}
