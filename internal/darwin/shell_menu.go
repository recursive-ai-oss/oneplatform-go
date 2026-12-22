//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/macmenu"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// macOS has one menu bar for the application. It shows the menus of the
// window in front when that window has some, else the program's own.
var (
	windowMenus  = map[*win][]macmenu.Item{}
	programMenus []macmenu.Item
)

func barItems(items []backend.MenuBarItem, fire func(string)) []macmenu.Item {
	out := make([]macmenu.Item, len(items))
	for i, it := range items {
		out[i] = macmenu.Item{Label: macmenu.Mnemonic(it.Label), Shortcut: it.Shortcut, Separator: it.Separator,
			Check: it.Check, Checked: it.Checked, Disabled: it.Disabled, Children: barItems(it.Children, fire)}
		if it.ID != "" && fire != nil {
			id := it.ID
			out[i].Do = func() { fire(id) }
		}
	}
	return out
}

// BarItems converts a menu bar to the items [SetProgramMenus] and the windows
// take; fire receives the ID of a chosen item on the main thread.
func BarItems(menus []backend.MenuBarMenu, fire func(string)) []macmenu.Item {
	out := make([]macmenu.Item, len(menus))
	for i, m := range menus {
		out[i] = macmenu.Item{Label: macmenu.Mnemonic(m.Title), Children: barItems(m.Items, fire)}
	}
	return out
}

// SetProgramMenus sets the menus shown when the window in front has none of
// its own. Main thread only.
func SetProgramMenus(items []macmenu.Item) {
	programMenus = items
	macmenu.SetMain(items, nil)
}

// SetMenuBar makes menus the menu bar while the window is in front; none
// returns it to the program's menus.
func (w *win) SetMenuBar(menus []backend.MenuBarMenu, fire func(string)) error {
	if w.closed {
		return backend.ErrClosed
	}
	if !ns.IsMainThread() {
		return backend.ErrUnsupported
	}
	ns.Pool(func() {
		if len(menus) == 0 {
			w.dropMenus()
			return
		}
		windowMenus[w] = BarItems(menus, fire)
		macmenu.SetMain(windowMenus[w], w)
	})
	return nil
}

// showMenus runs when the window comes to the front.
func (w *win) showMenus() {
	if m, ok := windowMenus[w]; ok {
		if macmenu.Owner() != any(w) {
			macmenu.SetMain(m, w)
		}
	} else if macmenu.Owner() != nil {
		macmenu.SetMain(programMenus, nil)
	}
}

func (w *win) dropMenus() {
	delete(windowMenus, w)
	if macmenu.Owner() == any(w) {
		macmenu.SetMain(programMenus, nil)
	}
}
