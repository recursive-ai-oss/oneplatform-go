//go:build windows

package windows

import (
	"errors"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/winmenu"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// menuBar is a window's native menu bar and what runs its items.
type menuBar struct {
	menu *winmenu.Menu
	fire func(string)
}

var _ backend.MenuBarSetter = (*win)(nil)

func barItems(in []backend.MenuBarItem) []winmenu.Item {
	out := make([]winmenu.Item, len(in))
	for i, it := range in {
		out[i] = winmenu.Item{ID: it.ID, Label: it.Label, Shortcut: it.Shortcut, Separator: it.Separator,
			Check: it.Check, Checked: it.Checked, Disabled: it.Disabled, Children: barItems(it.Children)}
	}
	return out
}

// SetMenuBar attaches a menu bar with SetMenu. Adding or removing the bar
// changes the client height, so the window is resized by the difference to
// keep the content size
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-setmenu).
func (w *win) SetMenuBar(menus []backend.MenuBarMenu, fire func(string)) error {
	var err error
	if !w.b.do(func() { err = w.setMenuBar(menus, fire) }) {
		return backend.ErrClosed
	}
	return err
}

func (w *win) setMenuBar(menus []backend.MenuBarMenu, fire func(string)) error {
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
		nb = &menuBar{menu: winmenu.Build(top, true, 1), fire: fire}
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
