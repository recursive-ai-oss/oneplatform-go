//go:build linux && !android

package oneplatform

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/accel"
	"recursiveai.org/go/oneplatform/internal/dbusmenu"
	"recursiveai.org/go/oneplatform/menu"
)

// Desktops with a global menu (a panel or title bar menu) draw a window's menu
// bar outside the window: the program serves it as a com.canonical.dbusmenu
// object and the window says where.

const (
	registrarName = "com.canonical.AppMenu.Registrar"
	registrarPath = dbus.ObjectPath("/com/canonical/AppMenu/Registrar")
	menuTimeout   = 2 * time.Second
)

// globalBar is a window's menu bar while the global menu has it.
type globalBar struct {
	conn  *dbus.Conn
	serve *dbusmenu.Menu
	path  dbus.ObjectPath
	xid   uint64 // the X11 window registered with the registrar, or 0
	menus []menu.Menu
}

// menuHost finds the program that shows global menus, and from the first call
// on reports its coming and going.
func (a *App) menuHost(ctx context.Context) (*dbus.Conn, error) {
	c, err := a.sessionBus(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoMenuHost, err)
	}
	if a.hostWatched != c {
		rule := dbus.MatchRule{Sender: "org.freedesktop.DBus", Path: "/org/freedesktop/DBus", Interface: "org.freedesktop.DBus", Member: "NameOwnerChanged"}
		_, err := c.Subscribe(ctx, rule, func(m *dbus.Message) {
			var name, old, owner string
			if m.Store(&name, &old, &owner) == nil && name == registrarName {
				a.Post(func() { a.menuHostChanged(owner != "") })
			}
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoMenuHost, err)
		}
		a.hostWatched = c
	}
	owned, err := c.NameHasOwner(ctx, registrarName)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoMenuHost, err)
	}
	if !owned {
		return nil, ErrNoMenuHost
	}
	return c, nil
}

func (a *App) menuHostChanged(available bool) {
	for _, w := range a.windows {
		w.dropGlobalMenu()
	}
	a.deliver(event.MenuHostChanged{Available: available})
}

func (w *Window) probeGlobalMenu() error {
	if !w.CanSetAppMenu() {
		return ErrNoMenuAddress
	}
	ctx, cancel := context.WithTimeout(context.Background(), menuTimeout)
	defer cancel()
	_, err := w.app.menuHost(ctx)
	return err
}

func (w *Window) setGlobalMenu(menus []menu.Menu) error {
	if len(menus) == 0 {
		w.dropGlobalMenu()
		return nil
	}
	if !w.CanSetAppMenu() {
		return ErrNoMenuAddress
	}
	ctx, cancel := context.WithTimeout(context.Background(), menuTimeout)
	defer cancel()
	if b := w.bar; b != nil {
		b.menus = cloneMenus(menus, 0)
		rev := b.serve.Set(dbusmenu.BarItems(b.menus))
		return b.conn.EmitSignal(ctx, b.path, dbusmenu.Iface, "LayoutUpdated", rev, int32(0))
	}
	c, err := w.app.menuHost(ctx)
	if err != nil {
		return err
	}
	a, id := w.app, w.id
	a.menuBars++
	b := &globalBar{conn: c, menus: cloneMenus(menus, 0), path: dbus.ObjectPath("/MenuBar/" + strconv.Itoa(a.menuBars))}
	// The click arrives on the bus connection's goroutine.
	b.serve = dbusmenu.New(dbusmenu.BarItems(b.menus), true, func(item string) { a.Post(func() { w.chose(id, item) }) })
	if err := c.Export(b.path, b.serve.Interface()); err != nil {
		return err
	}
	w.bar = b
	if err := w.SetAppMenu(c.UniqueName(), string(b.path)); err != nil {
		w.dropGlobalMenu()
		return fmt.Errorf("%w: %w", ErrNoMenuAddress, err)
	}
	// X11 window managers also learn the address from the registrar.
	if x, ok := strings.CutPrefix(w.PortalParent(), "x11:"); ok {
		if xid, err := strconv.ParseUint(x, 16, 32); err == nil {
			if _, err := c.Object(registrarName, registrarPath).Call(ctx, registrarName+".RegisterWindow", uint32(xid), b.path); err == nil {
				b.xid = xid
			}
		}
	}
	return nil
}

// dropGlobalMenu takes the menu bar back from the desktop.
func (w *Window) dropGlobalMenu() {
	b := w.bar
	if b == nil {
		return
	}
	w.bar = nil
	if b.xid != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), menuTimeout)
		defer cancel()
		_, _ = b.conn.Object(registrarName, registrarPath).Call(ctx, registrarName+".UnregisterWindow", uint32(b.xid))
	}
	_ = w.SetAppMenu("", "")
	b.conn.Unexport(b.path)
}

func (w *Window) globalMenu() []menu.Menu {
	if w.bar == nil {
		return nil
	}
	return cloneMenus(w.bar.menus, 0)
}

func cloneMenus(menus []menu.Menu, depth int) []menu.Menu {
	var items func([]menu.Item, int) []menu.Item
	items = func(in []menu.Item, depth int) []menu.Item {
		out := slices.Clone(in)
		for i := range out {
			if depth < maxMenuDepth {
				out[i].Children = items(out[i].Children, depth+1)
			} else {
				out[i].Children = nil
			}
		}
		return out
	}
	out := slices.Clone(menus)
	for i := range out {
		out[i].Items = items(out[i].Items, depth)
	}
	return out
}

func (w *Window) chooseGlobalMenuItem(path []string) bool {
	if w.bar == nil || len(path) < 2 {
		return false
	}
	i := slices.IndexFunc(w.bar.menus, func(m menu.Menu) bool { return accel.PlainLabel(m.Title) == accel.PlainLabel(path[0]) })
	if i < 0 {
		return false
	}
	items := w.bar.menus[i].Items
	for n, label := range path[1:] {
		j := slices.IndexFunc(items, func(it menu.Item) bool {
			return it.Kind != menu.Separator && !it.Hidden && accel.PlainLabel(it.Label) == accel.PlainLabel(label)
		})
		if j < 0 || items[j].Disabled {
			return false
		}
		if n == len(path)-2 {
			if len(items[j].Children) > 0 {
				return false
			}
			a, id, item := w.app, w.id, items[j].ID
			a.Post(func() { w.chose(id, item) })
			return true
		}
		items = items[j].Children
	}
	return false
}
