//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/internal/accel"
	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

// macDesktop is the macOS implementation of the desktop services: the menu
// bar, status items, popup menus, file panels, notifications, global hotkeys,
// screenshots, opening addresses and being asked to open them. Make one with
// [openMac] and close it to remove every status item and release every
// hotkey.
//
// AppKit belongs to the main thread. Methods may be called from any
// goroutine: calls from other goroutines run on the main thread while it
// pumps events (App.Events or App.Wait, or a panel opened there), so they wait for a
// program that is not pumping. What the user does arrives on channels like
// those of [Desktop], closed when the desktop is closed and buffering without
// bound.
type macDesktop struct {
	mu     sync.Mutex
	closed bool

	// Main thread only.
	trays   map[*macTray]bool
	panel   *panel
	hotkeys []macHotkey
	notes   noteState

	noteEvents *queue[NotificationEvent]
	shortcuts  *queue[ShortcutEvent]
	opened     *queue[Activation]
}

// callTimeout bounds calls that take no context while they wait for the main
// thread.
const callTimeout = 10 * time.Second

func macUnavailable(service, requirement string, err error) error {
	return &UnavailableError{Service: service, Requirement: requirement, Err: err}
}

// openMac starts the macOS desktop services. It needs a login session with a
// window server.
func openMac() (*macDesktop, error) {
	d := &macDesktop{trays: map[*macTray]bool{}, noteEvents: newQueue[NotificationEvent](),
		shortcuts: newQueue[ShortcutEvent](), opened: newQueue[Activation]()}
	var failed error
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	err := macwin.OnMain(ctx, func() {
		app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
		if app == 0 || ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "count") == 0 {
			failed = macUnavailable("macOS desktop", "a login session with a window server", nil)
			return
		}
		macmenu.EnsureMain()
		macwin.SetOpenHandler(func(urls []string) {
			a := Activation{Kind: OpenRequest, Args: urls, URIs: urls}
			d.opened.push(a)
		})
	})
	if err == nil {
		err = failed
	}
	if err != nil {
		d.closeQueues()
		return nil, err
	}
	return d, nil
}

func (d *macDesktop) closeQueues() {
	d.noteEvents.close()
	d.shortcuts.close()
	d.opened.close()
}

func (d *macDesktop) live() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	return nil
}

// do runs fn on the main thread if the desktop is open.
func (d *macDesktop) do(ctx context.Context, fn func()) error {
	if err := d.live(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return macwin.OnMain(ctx, fn)
}

func (d *macDesktop) soon(fn func()) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return d.do(ctx, fn)
}

// Close removes the status items, releases the hotkeys, restores the menu
// bar, ends an open panel and closes every events channel. It is safe to call
// more than once.
func (d *macDesktop) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	err := macwin.OnMain(ctx, func() {
		for t := range d.trays {
			t.remove()
		}
		d.unbindAll()
		if d.panel != nil {
			d.panel.end(false)
		}
		d.closeNotes()
		macwin.SetOpenHandler(nil)
	})
	d.closeQueues()
	return err
}

// OpenEvents returns the channel of addresses and files the system asks the
// application to open (-application:openURLs:): links of the schemes the
// bundle's Info.plist declares, and documents. Each arrives as an
// [OpenRequest]; treat the addresses as untrusted input. It needs an App
// created by this program, whose delegate receives them.
func (d *macDesktop) OpenEvents() <-chan Activation { return d.opened.out }

// ---- menus ----

// macItems converts a menu tree; choose receives the ID of a chosen item on
// the main thread.
func macItems(items []menu.Item, choose func(id string), depth int) []macmenu.Item {
	out := make([]macmenu.Item, len(items))
	for i, it := range items {
		m := macmenu.Item{Label: accel.PlainLabel(it.Label), Shortcut: it.Shortcut, Icon: it.Icon, Separator: it.Kind == menu.Separator,
			Check: it.Kind == menu.Check || it.Kind == menu.Radio, Checked: it.Checked, Disabled: it.Disabled, Hidden: it.Hidden}
		if len(it.Children) > 0 && depth < 16 {
			m.Children = macItems(it.Children, choose, depth+1)
		} else if choose != nil {
			id := it.ID
			m.Do = func() { choose(id) }
		}
		out[i] = m
	}
	return out
}

// ChooseMenuBarItem performs the enabled item of the menu bar at path (the menu's
// title, then a label per level), as a click would, and reports whether there
// is one.
func (d *macDesktop) ChooseMenuBarItem(path ...string) bool {
	ok := false
	_ = d.soon(func() { ok = macmenu.Choose(macmenu.MainMenu(), plainPath(path)) })
	return ok
}

// MenuBar returns the menus on the menu bar as they are now, the application
// menu first: the program's own, or those of the window in front. The items
// carry no IDs.
func (d *macDesktop) MenuBar() []menu.Menu {
	var out []menu.Menu
	_ = d.soon(func() {
		for _, m := range macmenu.Read(macmenu.MainMenu()) {
			if !m.Hidden {
				out = append(out, menu.Menu{Title: literal(m.Label), Items: menuItems(m.Children)})
			}
		}
	})
	return out
}

// literal writes a label read back from a native menu as [menu.Item.Label]
// spells it.
func literal(s string) string { return strings.ReplaceAll(s, "&", "&&") }

func plainPath(path []string) []string {
	out := make([]string, len(path))
	for i, p := range path {
		out[i] = accel.PlainLabel(p)
	}
	return out
}

func menuItems(items []macmenu.Item) []menu.Item {
	out := make([]menu.Item, 0, len(items))
	for _, it := range items {
		m := menu.Item{Label: literal(it.Label), Shortcut: it.Shortcut, Disabled: it.Disabled, Hidden: it.Hidden, Checked: it.Checked,
			Children: menuItems(it.Children)}
		switch {
		case it.Separator:
			m.Kind = menu.Separator
		case it.Check:
			m.Kind = menu.Check
		}
		out = append(out, m)
	}
	return out
}

// PopUpMenu shows items as a context menu with its corner at the desktop
// position at (points, origin at the top left of the primary screen) and
// waits for the user. It returns the chosen item's ID, or [ErrCanceled] when
// the menu was dismissed. Ending ctx closes the menu.
func (d *macDesktop) PopUpMenu(ctx context.Context, at placement.Point, items []menu.Item) (string, error) {
	var (
		chosen string
		picked bool
	)
	var stop func() bool
	err := d.do(ctx, func() {
		m := macmenu.Build("", macItems(items, func(id string) { chosen, picked = id, true }, 0))
		defer m.Release()
		if ctx.Done() != nil {
			menu := ns.Retain(m.ID)
			ended := make(chan struct{})
			stop = context.AfterFunc(ctx, func() {
				c, cancel := context.WithTimeout(context.Background(), callTimeout)
				defer cancel()
				_ = macwin.OnMain(c, func() {
					select {
					case <-ended:
					default:
						ns.Send(menu, "cancelTracking")
					}
					ns.Release(menu)
				})
			})
			defer func() {
				close(ended)
				if stop() {
					ns.Release(menu)
				}
			}()
		}
		// AppKit's screen coordinates grow upwards from the primary screen's
		// bottom left corner.
		screen := ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "objectAtIndex:", 0)
		h := ns.GetRect(screen, "frame").H
		ns.SendF(m.ID, "popUpMenuPositioningItem:atLocation:inView:", []uintptr{0, 0}, float64(at.X), h-float64(at.Y))
	})
	switch {
	case err != nil:
		return "", err
	case picked:
		return chosen, nil
	case ctx.Err() != nil:
		return "", ctx.Err()
	}
	return "", ErrCanceled
}

// ---- opening addresses ----

// OpenURL hands an http, https, mailto or tel address to the program the user
// chose for it (NSWorkspace openURL:). Anything else is [ErrInvalidURL] and
// nothing is launched.
func (d *macDesktop) OpenURL(ctx context.Context, address string) error {
	if err := ValidateURL(address); err != nil {
		return err
	}
	opened := false
	err := d.do(ctx, func() {
		u := ns.Send(ns.Class("NSURL"), "URLWithString:", ns.String(strings.TrimSpace(address)))
		if u != 0 {
			opened = ns.Bool(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "openURL:", u)
		}
	})
	if err == nil && !opened {
		err = macUnavailable("macOS handler for "+address, "a program registered for the address", nil)
	}
	return err
}
