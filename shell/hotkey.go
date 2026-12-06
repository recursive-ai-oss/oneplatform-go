package shell

import (
	"context"
	"errors"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const shortcutsIface = "org.freedesktop.portal.GlobalShortcuts"

// Shortcut is a global shortcut to bind.
type Shortcut struct {
	// ID identifies the shortcut in [ShortcutEvent]s. It must be unique in
	// its session.
	ID string
	// Description is shown to the user where the desktop lists shortcuts.
	Description string
	// Trigger is the preferred key combination in the shortcuts
	// specification's text form: modifiers CTRL, ALT, SHIFT, NUM, LOGO joined
	// with "+" before a keysym name, for example "CTRL+ALT+k" or
	// "LOGO+Print". The user may bind something else.
	Trigger string
}

// BoundShortcut is a shortcut as the desktop bound it.
type BoundShortcut struct {
	// ID is the [Shortcut.ID].
	ID string
	// Trigger is the desktop's description of the key combination the user
	// confirmed, which may differ from the one asked for; empty when the
	// desktop reports none.
	Trigger string
}

// ShortcutEvent is a global shortcut being pressed or released.
type ShortcutEvent struct {
	// ID is the [Shortcut.ID].
	ID string
	// Pressed is true when the key combination went down and false on
	// release.
	Pressed bool
	// Timestamp is the portal's event time, in the portal's units (the
	// shortcuts specification leaves the clock unspecified); use it only to
	// order events.
	Timestamp uint64
}

// ShortcutSession is a GlobalShortcuts portal session: the shortcuts bound
// in it work until it is closed.
type ShortcutSession struct {
	d      *Desktop
	handle dbus.ObjectPath
	events *queue[ShortcutEvent]
	subs   []*dbus.Subscription

	mu     sync.Mutex
	closed bool
}

// NewShortcutSession creates a portal session shortcuts can be bound in. It
// fails with an [*UnavailableError] on a desktop without the GlobalShortcuts
// portal.
func (d *Desktop) NewShortcutSession(ctx context.Context) (*ShortcutSession, error) {
	tok := d.token()
	res, err := d.portalRequest(ctx, shortcutsIface, "CreateSession", map[string]dbus.Variant{"session_handle_token": sv(tok)})
	if err != nil {
		return nil, unavailable(err, shortcutsIface, portalService, "a desktop that implements the GlobalShortcuts portal")
	}
	if err := responseError(shortcutsIface, res.Code); err != nil {
		return nil, err
	}
	h, _ := res.Results["session_handle"].Value.(string)
	if oh, ok := res.Results["session_handle"].Value.(dbus.ObjectPath); ok {
		h = string(oh)
	}
	if !dbus.ObjectPath(h).Valid() || h == "" {
		return nil, &PortalError{Service: shortcutsIface, Response: 2}
	}
	s := &ShortcutSession{d: d, handle: dbus.ObjectPath(h), events: newQueue[ShortcutEvent]()}
	for _, member := range []string{"Activated", "Deactivated"} {
		pressed := member == "Activated"
		sub, err := d.conn.Subscribe(ctx, dbus.MatchRule{Path: portalPath, Interface: shortcutsIface, Member: member}, func(m *dbus.Message) {
			var session dbus.ObjectPath
			var id string
			var ts uint64
			var details map[string]dbus.Variant
			if m.Store(&session, &id, &ts, &details) == nil && session == s.handle {
				s.events.push(ShortcutEvent{ID: id, Pressed: pressed, Timestamp: ts})
			}
		})
		if err != nil {
			s.Close()
			return nil, err
		}
		s.subs = append(s.subs, sub)
	}
	if !d.onClose(func() { s.Close() }) {
		s.Close()
		return nil, ErrClosed
	}
	return s, nil
}

// Handle returns the portal's session object path
// (/org/freedesktop/portal/desktop/session/...).
func (s *ShortcutSession) Handle() string { return string(s.handle) }

// Bind asks the desktop to bind the shortcuts, which usually shows the user a
// confirmation dialog, and returns what was bound. It returns [ErrCancelled]
// when the user declined, in which case nothing is bound.
func (s *ShortcutSession) Bind(ctx context.Context, shortcuts []Shortcut) ([]BoundShortcut, error) {
	type props = map[string]dbus.Variant
	list := make([]shortcutSpec, len(shortcuts))
	for i, sc := range shortcuts {
		p := props{"description": sv(sc.Description)}
		if sc.Trigger != "" {
			p["preferred_trigger"] = sv(sc.Trigger)
		}
		list[i] = shortcutSpec{sc.ID, p}
	}
	res, err := s.d.portalRequest(ctx, shortcutsIface, "BindShortcuts", nil, s.handle, list, "")
	if err != nil {
		return nil, err
	}
	if err := responseError(shortcutsIface, res.Code); err != nil {
		return nil, err
	}
	return boundShortcuts(res.Results["shortcuts"]), nil
}

// shortcutSpec is one (sa{sv}) of a BindShortcuts call.
type shortcutSpec struct {
	ID    string
	Props map[string]dbus.Variant
}

// boundShortcuts reads the a(sa{sv}) of a BindShortcuts response.
func boundShortcuts(v dbus.Variant) []BoundShortcut {
	out := []BoundShortcut{}
	items, _ := v.Value.([]any)
	for _, it := range items {
		st, ok := it.(dbus.Struct)
		if !ok || len(st) < 2 {
			continue
		}
		id, _ := st[0].(string)
		b := BoundShortcut{ID: id}
		switch props := st[1].(type) {
		case []dbus.DictEntry:
			for _, e := range props {
				if k, _ := e.Key.(string); k == "trigger_description" {
					b.Trigger = variantString(e.Value)
				}
			}
		case map[string]dbus.Variant:
			b.Trigger = variantString(props["trigger_description"])
		}
		out = append(out, b)
	}
	return out
}

func variantString(v any) string {
	if vv, ok := v.(dbus.Variant); ok {
		v = vv.Value
	}
	s, _ := v.(string)
	return s
}

// Events returns the channel of shortcut presses and releases; it is closed
// when the session closes.
func (s *ShortcutSession) Events() <-chan ShortcutEvent { return s.events.out }

// Close ends the session at the portal, which unbinds its shortcuts. It is
// safe to call more than once.
func (s *ShortcutSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, sub := range s.subs {
		sub.Close(ctx)
	}
	_, err := s.d.conn.Call(ctx, dbus.NewMethodCall(portalService, s.handle, "org.freedesktop.portal.Session", "Close"))
	s.events.close()
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		var e *dbus.Error
		if errors.As(err, &e) {
			return nil // the session already ended on the portal's side
		}
	}
	return err
}
