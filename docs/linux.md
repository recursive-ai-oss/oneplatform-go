# Linux notes

The library speaks Wayland, X11 and D-Bus over their sockets. It links no system library, so one binary runs across distributions.

## Wayland or X11

`BackendAuto`, the default, uses Wayland when `WAYLAND_DISPLAY` is usable and X11 otherwise. `App.Backend` says which. To choose:

```go
package app

import "recursiveai.org/go/oneplatform"

func x11(main func(*oneplatform.App) error) error {
	return oneplatform.Run(main, oneplatform.WithBackend(oneplatform.BackendX11))
}
```

Without a display `New` fails with `ErrNoDisplay`.

Wayland keeps some things from programs: placing windows, reading their position, taking focus unasked and keeping a window above others (see [windows](windows.md)).

## What the desktop must provide

| Feature | Needs |
|---|---|
| File dialogs, screenshots, global hotkeys, opening links, printing, sending input on Wayland | `xdg-desktop-portal` with a backend that has that portal |
| Tray icon | a StatusNotifierItem host |
| Notifications | the notification portal or a notification server |
| Global menu bar | a desktop that shows `com.canonical.dbusmenu` |
| Secrets | a Secret Service (GNOME Keyring, KWallet, KeePassXC) |
| Overlays | `wlr-layer-shell` |
| Accessibility | AT-SPI2 |
| Sound | PulseAudio or PipeWire |
| Speech | Speech Dispatcher |

What is missing is an error that names it, never a silent no-op.

A portal frontend with no backend accepts a request and never answers it, so these calls first ask the bus for a `org.freedesktop.impl.portal.*` service and fail at once with `*UnavailableError` where there is none (notifications go to the notification server instead). The check is skipped in Flatpak and Snap, which hide the names. A stand-in portal in a test has to own such a name.

## Telling the portal who is asking

Portals act per application ID. A program started from its desktop entry has one. Otherwise declare it:

```go
package app

import (
	"context"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/shell"
)

func openDesktop(ctx context.Context) (*shell.Desktop, error) {
	return shell.Open(ctx, shell.WithPortalApp(dbus.PortalApp{
		ID: "org.example.Notes", Name: "Notes", CreateDesktopEntry: true,
	}))
}
```
