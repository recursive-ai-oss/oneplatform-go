//go:build linux && !android

package appearance

import (
	"context"
	"fmt"
	"sync"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/pointers"
)

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	settingsIf = "org.freedesktop.portal.Settings"
)

// Watcher follows the desktop's preferences until it is closed. Its methods
// may be called from any goroutine.
type Watcher struct {
	conn *dbus.Conn
	mu   sync.Mutex
	st   state
}

// Watch reads the preferences on the session bus and calls onChange with the
// new values after each change. onChange runs on the connection's reading
// goroutine, one call at a time; it must not block. ctx bounds the setup only.
// It returns an error matching [ErrUnsupported] when the session has no bus or
// no settings portal.
func Watch(ctx context.Context, onChange func(Settings)) (*Watcher, error) {
	conn, err := dbus.DialSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	w := &Watcher{conn: conn}
	// Subscribe before reading, so that a change between the two is not lost.
	_, err = conn.Subscribe(ctx, dbus.MatchRule{Sender: portalName, Path: portalPath, Interface: settingsIf, Member: "SettingChanged"}, func(m *dbus.Message) {
		var ns, key string
		var v dbus.Variant
		if m.Store(&ns, &key, &v) != nil {
			return
		}
		w.mu.Lock()
		before := w.st.settings().withPointers(pointers.Read())
		w.st.set(ns, key, v.Value)
		after := w.st.settings().withPointers(pointers.Read())
		w.mu.Unlock()
		if after != before && onChange != nil {
			onChange(after)
		}
	})
	if err == nil {
		err = w.read(ctx)
	}
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return w, nil
}

func (w *Watcher) read(ctx context.Context) error {
	reply, err := w.conn.Object(portalName, portalPath).Call(ctx, settingsIf+".ReadAll", []string{nsFreedesktop, nsGNOME, nsKDE, nsKDEGeneral})
	if err != nil {
		return err
	}
	var all map[string]map[string]dbus.Variant
	if err := reply.Store(&all); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for ns, keys := range all {
		for k, v := range keys {
			w.st.set(ns, k, v.Value)
		}
	}
	return nil
}

// Settings returns the preferences as last read.
func (w *Watcher) Settings() Settings {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.st.settings().withPointers(pointers.Read())
}

// Close stops watching.
func (w *Watcher) Close() error { return w.conn.Close() }
