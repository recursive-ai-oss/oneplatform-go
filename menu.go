package oneplatform

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/menu"
)

// Errors of opening a menu.
var (
	// ErrMenuOpen means the window's context menu is already open.
	ErrMenuOpen = errors.New("oneplatform: a menu is already open")
	// ErrInvalidMenu means the menu has no items, an item without an ID, two
	// items with one ID, submenus more than 8 deep or more than 4096 entries.
	ErrInvalidMenu = errors.New("oneplatform: invalid menu")
)

const (
	maxMenuDepth = 8
	maxMenuItems = 4096
)

// CanShowContextMenu reports whether the system draws context menus for the
// program: Windows and macOS do. X11, Wayland and the browser have no such
// service; the program draws its own there.
// [event.ContextMenuRequested] says on every system when to open one.
func (w *Window) CanShowContextMenu() bool {
	m, ok := w.impl.(backend.ContextMenuer)
	return ok && m.ContextMenuSupported()
}

// ShowContextMenu opens the system's popup menu with its corner at x, y, in
// the coordinates of pointer events, and returns at once. The answer is one
// [event.ContextMenuClosed]. Every item that is not a separator or a submenu
// needs an ID of its own.
//
// The system runs a menu loop of its own while the menu is open. On macOS
// that loop runs inside [App.Wait], which does not return until the menu
// closes: see [App.SetMenuLoopHandler]. Call from the app's goroutine.
//
// The error is [ErrUnsupported] where [Window.CanShowContextMenu] is false,
// [ErrInvalidMenu] or [ErrMenuOpen].
func (w *Window) ShowContextMenu(items []menu.Item, x, y float32) error {
	if w.closed {
		return ErrClosed
	}
	if !w.CanShowContextMenu() {
		return ErrUnsupported
	}
	if math.IsNaN(float64(x+y)) || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) {
		return fmt.Errorf("%w: the position is not finite", ErrInvalidMenu)
	}
	if len(items) == 0 {
		return fmt.Errorf("%w: no items", ErrInvalidMenu)
	}
	ids, count := map[string]bool{}, 0
	copied, err := copyMenu(items, 0, ids, &count)
	if err != nil {
		return err
	}
	if w.menu != nil {
		return ErrMenuOpen
	}
	w.menu = copied
	if err := w.impl.(backend.ContextMenuer).ShowContextMenu(copied, x, y); err != nil {
		w.menu = nil
		return err
	}
	return nil
}

func copyMenu(items []menu.Item, depth int, ids map[string]bool, count *int) ([]menu.Item, error) {
	if *count += len(items); *count > maxMenuItems {
		return nil, fmt.Errorf("%w: more than %d entries", ErrInvalidMenu, maxMenuItems)
	}
	out := slices.Clone(items)
	for i, it := range out {
		switch {
		case it.Kind == menu.Separator:
			out[i] = menu.Item{Kind: menu.Separator}
		case len(it.Children) > 0:
			if depth == maxMenuDepth {
				return nil, fmt.Errorf("%w: submenus more than %d deep", ErrInvalidMenu, maxMenuDepth)
			}
			sub, err := copyMenu(it.Children, depth+1, ids, count)
			if err != nil {
				return nil, err
			}
			out[i].ID, out[i].Children = "", sub
		case it.ID == "":
			return nil, fmt.Errorf("%w: %q has no ID", ErrInvalidMenu, it.Label)
		case ids[it.ID]:
			return nil, fmt.Errorf("%w: two items have the ID %q", ErrInvalidMenu, it.ID)
		default:
			ids[it.ID] = true
		}
	}
	return out, nil
}

// SetMenuLoopHandler sets a function that keeps the program going while a
// system menu holds the event loop, as a context menu does on macOS. fn runs
// on the app's goroutine, about twenty times a second for as long as the menu
// is open. It may draw, run work handed over by other goroutines and close the
// menu with [Window.DismissContextMenu]; it must not call [App.Wait] or
// [App.Poll]. macOS also calls it once when something is dropped on a window,
// so that the drop can be finished before the source is answered. nil, the
// default, removes it. Other systems never call it. Call from the app's
// goroutine.
func (a *App) SetMenuLoopHandler(fn func()) {
	if m, ok := a.be.(backend.MenuLooper); ok {
		m.SetMenuLoopHandler(fn)
	}
}

// DismissContextMenu closes the open context menu, if any; its
// [event.ContextMenuClosed] has an empty ID.
func (w *Window) DismissContextMenu() {
	if w.menu != nil {
		w.impl.(backend.ContextMenuer).EndContextMenu("")
	}
}

// ContextMenu returns the items of the window's open context menu, or nil. The
// caller must not change them. With [WithHeadlessMenus] a test drives a
// program's menus this way.
func (j *Injector) ContextMenu(win *Window) []menu.Item { return win.menu }

// ChooseContextMenuItem picks an item of the open context menu as the user
// would. It reports false when no menu is open or the item does not exist or
// is disabled.
func (j *Injector) ChooseContextMenuItem(win *Window, id string) bool {
	if id == "" || !enabledItem(win.menu, id) {
		return false
	}
	win.impl.(backend.ContextMenuer).EndContextMenu(id)
	return true
}

func enabledItem(items []menu.Item, id string) bool {
	for _, it := range items {
		if it.Disabled || it.Hidden {
			continue
		}
		if it.ID == id || enabledItem(it.Children, id) {
			return true
		}
	}
	return false
}

// CanShowWindowMenu reports whether [Window.ShowWindowMenu] has a menu to
// open: the system's on Windows, the compositor's on Wayland, the window
// manager's on X11 where it offers one.
func (w *Window) CanShowWindowMenu() bool {
	m, ok := w.impl.(backend.WindowMenuer)
	return ok && m.WindowMenuSupported()
}

// DismissEditMenu closes the window's text edit menu as the user would,
// raising [event.EditMenuDismissed].
func (j *Injector) DismissEditMenu(win *Window) {
	if win.edit != nil {
		win.HideEditMenu()
		j.post(event.EditMenuDismissed{Target: tgt(win)})
	}
}

// EditMenu returns the text edit menu the window shows, if any.
func (j *Injector) EditMenu(win *Window) (EditMenu, bool) {
	if win.edit == nil {
		return EditMenu{}, false
	}
	return *win.edit, true
}

// ChooseEditAction picks from the text edit menu as the user would. It reports
// false for an action the menu does not offer.
func (j *Injector) ChooseEditAction(win *Window, a event.EditAction) bool {
	m := win.edit
	if m == nil || !slices.Contains(m.Actions, a) && !slices.ContainsFunc(m.Items, func(i EditItem) bool { return i.Action == a }) {
		return false
	}
	win.HideEditMenu()
	j.post(event.EditMenuChosen{Target: tgt(win), Action: a})
	return true
}

// closeMenus ends the menus of a window that is closing.
func (w *Window) closeMenus() {
	w.HideEditMenu()
	if w.menu != nil {
		w.impl.(backend.ContextMenuer).EndContextMenu("")
	}
	// A backend that answers later would find the window gone.
	if w.menu != nil {
		w.menu = nil
		w.app.push(event.ContextMenuClosed{Target: event.Target{Window: w.id}})
	}
}

// menuClosed records the end of a window's context menu; it reports false for
// news of a menu already over.
func (a *App) menuClosed(window event.WindowID) bool {
	for _, w := range a.windows {
		if w.id == window && w.menu != nil {
			w.menu = nil
			return true
		}
	}
	return false
}
