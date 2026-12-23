//go:build windows

package windows

import (
	"errors"
	"strings"

	"recursiveai.org/go/oneplatform/internal/backend"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winmenu"
	"recursiveai.org/go/oneplatform/menu"
)

// menuBar is a window's native menu bar and what runs its items.
type menuBar struct {
	menu  *winmenu.Menu
	model []menu.Menu
	fire  func(string)
}

var _ backend.MenuBarSetter = (*win)(nil)

func barItems(in []menu.Item) []winmenu.Item {
	out := make([]winmenu.Item, len(in))
	for i, it := range in {
		out[i] = winmenu.Item{ID: it.ID, Label: it.Label, Shortcut: it.Shortcut, Separator: it.Kind == menu.Separator,
			Check: it.Kind == menu.Check || it.Kind == menu.Radio, Checked: it.Checked, Disabled: it.Disabled, Hidden: it.Hidden, Children: barItems(it.Children)}
	}
	return out
}

// SetMenuBar attaches a menu bar with SetMenu. Adding or removing the bar
// changes the client height, so the window is resized by the difference to
// keep the content size
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setmenu).
func (w *win) SetMenuBar(menus []menu.Menu, fire func(string)) error {
	var err error
	if !w.b.do(func() { err = w.setMenuBar(menus, fire) }) {
		return backend.ErrClosed
	}
	return err
}

func (w *win) setMenuBar(menus []menu.Menu, fire func(string)) error {
	if w.closed {
		return backend.ErrClosed
	}
	if w.frame != backend.FrameServer {
		return errors.Join(backend.ErrUnsupported, errors.New("a window whose frame the program draws has no menu bar"))
	}
	before, _ := w32.GetClientRect(w.hwnd)
	var nb *menuBar
	if len(menus) > 0 {
		top := make([]winmenu.Item, len(menus))
		for i, m := range menus {
			top[i] = winmenu.Item{Label: m.Title, Children: barItems(m.Items)}
		}
		nb = &menuBar{menu: winmenu.Build(top, true, 1), model: cloneMenus(menus), fire: fire}
	}
	old := w.bar
	w.bar = nb
	var h uintptr
	if nb != nil {
		h = nb.menu.Handle
	}
	w32.SetMenu(w.hwnd, h)
	if old != nil {
		old.menu.Destroy()
	}
	after, _ := w32.GetClientRect(w.hwnd)
	if d := int32(before.H() - after.H()); d != 0 && !w.fullscreen && !w32.IsZoomed(w.hwnd) {
		if r, ok := w32.GetWindowRect(w.hwnd); ok {
			w32.SetWindowPos(w.hwnd, 0, 0, 0, int32(r.W()), int32(r.H())+d, w32.SWP_NOMOVE|w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
		}
	}
	return nil
}

var _ backend.MenuBarReader = (*win)(nil)

func cloneMenus(in []menu.Menu) []menu.Menu {
	out := append([]menu.Menu(nil), in...)
	for i := range out {
		out[i].Items = cloneItems(out[i].Items)
	}
	return out
}

func cloneItems(in []menu.Item) []menu.Item {
	out := append([]menu.Item(nil), in...)
	for i := range out {
		out[i].Children = cloneItems(out[i].Children)
	}
	return out
}

// MenuBar returns a copy of the menus on the bar.
func (w *win) MenuBar() (out []menu.Menu) {
	w.b.do(func() {
		if w.bar != nil {
			out = cloneMenus(w.bar.model)
		}
	})
	return out
}

// ChooseMenuBarItem runs the item at path, labels compared without mnemonic
// markers.
func (w *win) ChooseMenuBarItem(path []string) (ok bool) {
	var fire func(string)
	var id string
	w.b.do(func() {
		if w.bar == nil || len(path) < 2 {
			return
		}
		for _, m := range w.bar.model {
			if plain(m.Title) == plain(path[0]) {
				id, ok = findItem(m.Items, path[1:])
				fire = w.bar.fire
				break
			}
		}
		// On the window's thread, where a click's callback runs too.
		if ok && fire != nil {
			fire(id)
		}
	})
	return ok
}

func findItem(items []menu.Item, path []string) (string, bool) {
	for _, it := range items {
		if it.Kind == menu.Separator || plain(it.Label) != plain(path[0]) {
			continue
		}
		switch {
		case it.Disabled:
			return "", false
		case len(path) == 1:
			return it.ID, len(it.Children) == 0
		default:
			return findItem(it.Children, path[1:])
		}
	}
	return "", false
}

// plain drops mnemonic markers: "&Save" is "Save" and "&&" is "&".
func plain(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(s, "&&", "\x00"), "&", ""), "\x00", "&")
}

// command runs the item behind a WM_COMMAND from the bar.
func (m *menuBar) command(id uint32) {
	if name, ok := m.menu.Commands[id]; ok && name != "" && m.fire != nil {
		m.fire(name)
	}
}

// accelerator runs the item whose shortcut the key press completes and
// reports whether it did; a disabled item has no accelerator.
func (m *menuBar) accelerator(vk uint16) bool {
	ctrl := w32.GetKeyState(w32.VK_CONTROL) < 0
	shift := w32.GetKeyState(w32.VK_SHIFT) < 0
	alt := w32.GetKeyState(0x12) < 0
	for _, a := range m.menu.Shortcuts {
		if a.VK == vk && a.Ctrl == ctrl && a.Shift == shift && a.Alt == alt && m.fire != nil {
			m.fire(a.ID)
			return true
		}
	}
	return false
}
