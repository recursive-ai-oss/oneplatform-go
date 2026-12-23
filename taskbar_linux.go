//go:build linux && !android

package oneplatform

import (
	"context"
	"errors"
	"os"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// Linux docks and task managers that show a badge or progress listen for the
// com.canonical.Unity.LauncherEntry signal, which names the application by its
// desktop file.

// sessionBus returns the app's connection to the session bus.
func (a *App) sessionBus(ctx context.Context) (*dbus.Conn, error) {
	if a.bus != nil && a.bus.Err() == nil {
		return a.bus, nil
	}
	if a.cfg.env("DBUS_SESSION_BUS_ADDRESS") == "" && os.Getenv("XDG_RUNTIME_DIR") == "" {
		return nil, errors.New("no session bus is named by the environment")
	}
	c, err := dbus.DialSession(ctx)
	if err != nil {
		return nil, err
	}
	a.bus = c
	return c, nil
}

func (w *Window) launcherReady() bool {
	if k := w.app.be.Kind(); k != backend.X11 && k != backend.Wayland || w.Closed() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := w.app.sessionBus(ctx)
	return err == nil
}

func (w *Window) updateLauncher() error {
	if k := w.app.be.Kind(); k != backend.X11 && k != backend.Wayland || w.Closed() {
		return ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := w.app.sessionBus(ctx)
	if err != nil {
		return ErrUnsupported
	}
	shown := w.progressState != ProgressNone
	return c.EmitSignal(ctx, "/com/canonical/unity/launcherentry/1", "com.canonical.Unity.LauncherEntry", "Update",
		"application://"+w.appID+".desktop", map[string]dbus.Variant{
			"count":            {Sig: "x", Value: int64(w.badge)},
			"count-visible":    {Sig: "b", Value: w.badge > 0},
			"progress":         {Sig: "d", Value: w.progress},
			"progress-visible": {Sig: "b", Value: shown},
		})
}

func (a *App) closeBus() {
	if a.bus != nil {
		_ = a.bus.Close()
		a.bus, a.hostWatched = nil, nil
	}
}
