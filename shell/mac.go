//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"image"
	"strings"
	"sync"
	"time"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
)

// MacDesktop is the macOS implementation of the desktop services: the menu
// bar, status items, popup menus, file panels, notifications, global hotkeys,
// screenshots, opening addresses and being asked to open them. Make one with
// [OpenMac] and close it to remove every status item and release every
// hotkey.
//
// AppKit belongs to the main thread. Methods may be called from any
// goroutine: calls from other goroutines run on the main thread while it
// pumps events (App.Pump, or a panel opened there), so they wait for a
// program that is not pumping. What the user does arrives on channels like
// those of [Desktop], closed when the desktop is closed and buffering without
// bound.
type MacDesktop struct {
	mu     sync.Mutex
	closed bool

	// Main thread only.
	trays   map[*MacTray]bool
	panel   *panel
	hotkeys []macHotkey
	notes   noteState

	menuEvents *queue[MenuEvent]
	noteEvents *queue[NotificationEvent]
	shortcuts  *queue[ShortcutEvent]
	opened     *queue[Activation]
}

// MenuEvent is the user choosing an item of the menu bar.
type MenuEvent struct {
	// ItemID is the [MenuItem.ID] of the item.
	ItemID string
}

// Menu is one menu of the menu bar: its title and items.
type Menu struct {
	Title string
	Items []MenuItem
}

// callTimeout bounds calls that take no context while they wait for the main
// thread.
const callTimeout = 10 * time.Second

func macUnavailable(service, requirement string, err error) error {
	return &UnavailableError{Service: service, Requirement: requirement, Err: err}
}

// OpenMac starts the macOS desktop services. It needs a login session with a
// window server.
func OpenMac() (*MacDesktop, error) {
	d := &MacDesktop{trays: map[*MacTray]bool{}, menuEvents: newQueue[MenuEvent](), noteEvents: newQueue[NotificationEvent](),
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

func (d *MacDesktop) closeQueues() {
	d.menuEvents.close()
	d.noteEvents.close()
	d.shortcuts.close()
	d.opened.close()
}

func (d *MacDesktop) live() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrClosed
	}
	return nil
}

// do runs fn on the main thread if the desktop is open.
func (d *MacDesktop) do(ctx context.Context, fn func()) error {
	if err := d.live(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return macwin.OnMain(ctx, fn)
}

func (d *MacDesktop) soon(fn func()) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return d.do(ctx, fn)
}

// Close removes the status items, releases the hotkeys, restores the menu
// bar, ends an open panel and closes every events channel. It is safe to call
// more than once.
func (d *MacDesktop) Close() error {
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
		macwin.SetProgramMenus(nil)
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
func (d *MacDesktop) OpenEvents() <-chan Activation { return d.opened.out }

// ---- menus ----

// macItems converts a menu tree; choose receives the ID of a chosen item on
// the main thread.
func macItems(items []MenuItem, choose func(id string), depth int) []macmenu.Item {
	out := make([]macmenu.Item, len(items))
	for i, it := range items {
		m := macmenu.Item{Label: it.Label, Shortcut: it.Shortcut, Icon: it.Icon, Separator: it.Kind == MenuSeparator,
			Check: it.Kind == MenuCheck, Checked: it.Checked, Disabled: it.Disabled, Hidden: it.Hidden}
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

// SetMenuBar replaces the program's menus, which follow the application menu
// on the menu bar; none leaves the application menu alone. A chosen item, by
// pointer, keyboard or [MenuItem.Shortcut] (where Ctrl is Command), arrives on
// [MacDesktop.MenuEvents]. Checks and enabled state are the program's: call
// SetMenuBar again to change them. A window with a menu bar of its own
// ([recursiveai.org/go/oneplatform.Window.SetMenuBar]) shows that one while it
// is in front.
func (d *MacDesktop) SetMenuBar(menus []Menu) error {
	return d.soon(func() {
		items := make([]macmenu.Item, len(menus))
		for i, m := range menus {
			items[i] = macmenu.Item{Label: m.Title, Children: macItems(m.Items, func(id string) {
				d.menuEvents.push(MenuEvent{ItemID: id})
			}, 0)}
		}
		macwin.SetProgramMenus(items)
	})
}

// ChooseMenuItem performs the enabled item of the menu bar at path (the menu's
// title, then a label per level), as a click would, and reports whether there
// is one.
func (d *MacDesktop) ChooseMenuItem(path ...string) bool {
	ok := false
	_ = d.soon(func() { ok = macmenu.Choose(macmenu.MainMenu(), path) })
	return ok
}

// MenuEvents returns the channel of items chosen from the menu bar set by
// [MacDesktop.SetMenuBar].
func (d *MacDesktop) MenuEvents() <-chan MenuEvent { return d.menuEvents.out }

// PopUpMenu shows items as a context menu with its corner at the desktop
// position at (points, origin at the top left of the primary screen) and
// waits for the user. It returns the chosen item's ID, or [ErrCancelled] when
// the menu was dismissed. Ending ctx closes the menu.
func (d *MacDesktop) PopUpMenu(ctx context.Context, at image.Point, items []MenuItem) (string, error) {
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
	return "", ErrCancelled
}

// ---- opening addresses ----

// OpenURL hands an http, https, mailto or tel address to the program the user
// chose for it (NSWorkspace openURL:). Anything else is [ErrInvalidURL] and
// nothing is launched.
func (d *MacDesktop) OpenURL(ctx context.Context, address string) error {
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
