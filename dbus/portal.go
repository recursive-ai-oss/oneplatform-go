package dbus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// PortalState says how declaring the application id to the desktop portal went.
type PortalState uint8

// Registration states.
const (
	// PortalNotRequested means no id is set, or no portal call has needed
	// the registration yet.
	PortalNotRequested PortalState = iota
	// PortalRegistered means the portal accepted the id.
	PortalRegistered
	// PortalUnavailable means the portal has no Registry interface (an
	// older portal): calls go on without an id.
	PortalUnavailable
	// PortalFailed means the portal refused the id; see
	// [PortalRegistration.Note].
	PortalFailed
)

// String returns the value's name.
func (s PortalState) String() string {
	return [...]string{"NotRequested", "Registered", "Unavailable", "Failed"}[s]
}

// PortalApp identifies a program to xdg-desktop-portal. The portal works the
// id out from how the program was started (a .desktop activation or a systemd
// scope); a program started directly has neither, and the portal's Registry
// interface lets it declare the id itself.
type PortalApp struct {
	// ID is the application id, for example "org.example.App". Empty means
	// the connection declares nothing.
	ID string
	// Name is the display name written into a created desktop entry.
	Name string
	// CreateDesktopEntry writes a hidden entry (NoDisplay=true) for ID to
	// $XDG_DATA_HOME/applications when none exists, because the portal only
	// accepts ids that match one. An existing entry is never overwritten or
	// removed; nothing is written unless this is set.
	CreateDesktopEntry bool
}

// PortalRegistration is the outcome of declaring the application id.
type PortalRegistration struct {
	// State is the outcome.
	State PortalState
	// Note carries the portal's reason for [PortalFailed].
	Note string
}

type portalState struct {
	mu   sync.Mutex
	app  PortalApp
	done bool
	reg  PortalRegistration
}

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = ObjectPath("/org/freedesktop/portal/desktop")
)

// SetPortalApp sets the application id the connection declares to the portal
// at the first [Conn.RegisterPortalApp]. Set it right after connecting, before
// any portal call. It has no effect once registration ran.
func (c *Conn) SetPortalApp(app PortalApp) {
	c.portal.mu.Lock()
	defer c.portal.mu.Unlock()
	if !c.portal.done {
		c.portal.app = app
	}
}

// PortalRegistration reports the registration state: [PortalNotRequested] until
// [Conn.RegisterPortalApp] ran with an id.
func (c *Conn) PortalRegistration() PortalRegistration {
	c.portal.mu.Lock()
	defer c.portal.mu.Unlock()
	return c.portal.reg
}

// RegisterPortalApp declares the id set with [Conn.SetPortalApp] to the portal
// (org.freedesktop.host.portal.Registry.Register), once per connection: portal
// services call it before their first portal call, since the portal accepts
// the declaration only before any other call and only once. Later calls return
// the first outcome. Without an id nothing is sent.
func (c *Conn) RegisterPortalApp(ctx context.Context) PortalRegistration {
	p := &c.portal
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done || p.app.ID == "" {
		return p.reg
	}
	p.done = true
	if p.app.CreateDesktopEntry {
		if err := writeDesktopEntry(p.app); err != nil {
			p.reg = PortalRegistration{State: PortalFailed, Note: "creating the desktop entry: " + err.Error()}
			return p.reg
		}
	}
	_, err := c.Call(ctx, NewMethodCall(portalName, portalPath, "org.freedesktop.host.portal.Registry", "Register",
		p.app.ID, map[string]Variant{}))
	var e *Error
	switch {
	case err == nil:
		p.reg = PortalRegistration{State: PortalRegistered}
	case errors.As(err, &e) && (e.Name == ErrorNameUnknownMethod || e.Name == ErrorNameUnknownInterface ||
		e.Name == ErrorNameUnknownObject || e.Name == ErrorNameServiceUnknown || e.Name == ErrorNameNameHasNoOwner):
		p.reg = PortalRegistration{State: PortalUnavailable}
	default:
		p.reg = PortalRegistration{State: PortalFailed, Note: err.Error()}
	}
	return p.reg
}

// DesktopEntryPath returns where the portal looks for the entry of id:
// $XDG_DATA_HOME/applications/<id>.desktop, with $HOME/.local/share as the
// default data home.
func DesktopEntryPath(id string) string {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "applications", id+".desktop")
}

func writeDesktopEntry(app PortalApp) error {
	path := DesktopEntryPath(app.ID)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	exec := os.Getenv("APPIMAGE")
	if exec == "" {
		exec, _ = os.Executable()
	}
	name := app.Name
	if name == "" {
		name = app.ID
	}
	clean := func(s string) string { return strings.NewReplacer("\n", " ", "\r", " ").Replace(s) }
	text := "[Desktop Entry]\nType=Application\nName=" + clean(name) + "\nExec=" + clean(exec) + "\nNoDisplay=true\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// O_EXCL: never overwrite an entry that appeared since the check above.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return err
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// IsPortalAppIDRequired reports whether err is the portal's refusal of a call
// because it could not attribute it to an application id
// (org.freedesktop.portal.Error.NotAllowed, "An app id is required"). The fix
// is [Conn.SetPortalApp] before the first portal call.
func IsPortalAppIDRequired(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Name == "org.freedesktop.portal.Error.NotAllowed" &&
		strings.Contains(strings.ToLower(e.Text), "app id is required")
}
