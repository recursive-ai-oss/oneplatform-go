package oneplatform

import "recursiveai.org/go/oneplatform/internal/backend"

// MenuBarItem is one entry of a menu in a window's menu bar. Label and
// Shortcut follow the native menu: a & before a letter marks its mnemonic
// (&& is a literal &), and Shortcut such as "Ctrl+Shift+S" is shown beside the
// label and runs the item when pressed in the window. A disabled item has no
// shortcut. Children make the entry a submenu.
type MenuBarItem = backend.MenuBarItem

// MenuBarMenu is one menu on the bar: its Title and Items.
type MenuBarMenu = backend.MenuBarMenu

// SetMenuBar gives the window a native menu bar, replacing any earlier one;
// no menus removes it. onItem is called with the ID of the chosen item, for a
// click, a mnemonic or a shortcut. It runs on the window system's own thread:
// hand the ID to another goroutine and return, and do not call the window from
// inside it.
//
// Adding or removing the bar keeps the content size: the window frame grows or
// shrinks by the bar's height. Windows and macOS have native menu bars.
// Elsewhere, and on Windows for a window whose frame the program draws (no
// decorations), the error matches [ErrUnsupported].
//
// macOS has one menu bar for the application, at the top of the screen: it
// shows the menus of the window in front after the application menu. There
// call SetMenuBar on the main thread; a shortcut's Ctrl is Command.
func (w *Window) SetMenuBar(menus []MenuBarMenu, onItem func(id string)) error {
	if s, ok := w.impl.(backend.MenuBarSetter); ok {
		return s.SetMenuBar(menus, onItem)
	}
	return ErrUnsupported
}
