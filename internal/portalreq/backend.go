package portalreq

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

// backendPrefix starts the bus names of the programs that carry out what the
// portal frontend accepts.
const backendPrefix = "org.freedesktop.impl.portal."

// backed lists the portals the frontend hands to a backend. With none it takes
// the request and never answers, which looks like a dialog the user has not
// closed, so a clock cannot tell them apart: the bus is asked instead.
var backed = []string{"FileChooser", "Screenshot", "GlobalShortcuts", "Print", "Notification",
	"Background", "RemoteDesktop", "ScreenCast"}

// Sandboxed reports a Flatpak or Snap, whose bus proxy hides other services'
// names. A variable so that tests can stand in.
var Sandboxed = func() bool {
	_, err := os.Stat("/.flatpak-info")
	return err == nil || os.Getenv("SNAP") != ""
}

// NoBackend reports that iface needs a portal backend and none is running or
// can be started. It answers false whenever it cannot tell.
func NoBackend(ctx context.Context, c *dbus.Conn, iface string) bool {
	if !slices.Contains(backed, strings.TrimPrefix(iface, "org.freedesktop.portal.")) || Sandboxed() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, list := range []string{"ListNames", "ListActivatableNames"} {
		reply, err := c.Call(ctx, dbus.NewMethodCall("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", list))
		var names []string
		if err != nil || reply.Store(&names) != nil {
			return false
		}
		if slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, backendPrefix) }) {
			return false
		}
	}
	return true
}

// MissingBackend says what to install.
const MissingBackend = "an XDG desktop portal backend (a service named " + backendPrefix + "*), such as xdg-desktop-portal-gtk or xdg-desktop-portal-kde"
