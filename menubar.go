package oneplatform

import (
	"fmt"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/menu"
)

var (
	// ErrNoMenuHost means nothing on this Linux desktop shows global menus:
	// draw the menu bar in the window. It matches [ErrUnsupported].
	ErrNoMenuHost = fmt.Errorf("oneplatform: no global menu on this desktop: %w", ErrUnsupported)
	// ErrNoMenuAddress means this window cannot tell the desktop where its
	// menu is (a popup, or a window system with no way to say). It matches
	// [ErrUnsupported].
	ErrNoMenuAddress = fmt.Errorf("oneplatform: the window cannot carry a menu address: %w", ErrUnsupported)
)

// SetMenuBar gives the window the system's menu bar, replacing any earlier
// one; no menus removes it. A click, a mnemonic or a shortcut
// ([menu.Item.Shortcut]) on an item arrives as [event.MenuChosen] with its ID.
// Where there is no system menu bar the error matches [ErrUnsupported]: draw one
// in the window. [Window.ProbeMenuBar] says so beforehand.
//
// Windows and macOS have native menu bars. Adding or removing the bar keeps the
// content size: the window frame grows or shrinks by the bar's height. Windows
// has none for a window whose frame the program draws (no decorations). macOS
// has one menu bar for the application, at the top of the screen: it shows the
// menus of the window in front after the application menu, a shortcut's Ctrl is
// Command, and the call must be made on the main thread.
//
// On Linux the bar is the desktop's global menu, in a panel or title bar
// (com.canonical.dbusmenu over the session bus the environment names, the
// headless backend included). The desktop shows the items; it does not run
// their shortcuts. The error is [ErrNoMenuHost] or [ErrNoMenuAddress] where it
// would not be shown. When such a program starts or stops,
// [event.MenuHostChanged] arrives and the bar is withdrawn: call SetMenuBar
// again.
func (w *Window) SetMenuBar(menus []menu.Menu) error {
	if w.closed {
		return ErrClosed
	}
	s, ok := w.impl.(backend.MenuBarSetter)
	if !ok {
		return w.setGlobalMenu(menus)
	}
	a, id := w.app, w.id
	// The backend calls on the window system's thread.
	return s.SetMenuBar(menus, func(item string) { a.Post(func() { w.chose(id, item) }) })
}

func (w *Window) chose(id event.WindowID, item string) {
	if !w.closed {
		w.app.deliver(event.MenuChosen{Target: event.Target{Window: id}, ID: item})
	}
}

// ProbeMenuBar reports whether [Window.SetMenuBar] would show a menu bar: nil,
// or the error it would return.
func (w *Window) ProbeMenuBar() error {
	if w.closed {
		return ErrClosed
	}
	if _, ok := w.impl.(backend.MenuBarSetter); !ok {
		return w.probeGlobalMenu()
	}
	if w.app.be.Kind() == backend.Win32 && w.Decoration() == FrameClient {
		return ErrUnsupported
	}
	return nil
}

// MenuBar returns a copy of the menus [Window.SetMenuBar] gave the window, or
// nil when it has no menu bar.
func (w *Window) MenuBar() []menu.Menu {
	if r, ok := w.impl.(backend.MenuBarReader); ok {
		return r.MenuBar()
	}
	return w.globalMenu()
}

// ChooseMenuBarItem runs the menu bar item at path, a menu's title then one
// label per level, compared without mnemonic markers, as a click would:
// [event.MenuChosen] follows at the next [App.Poll] or [App.Wait]. It reports
// false for an item that does not exist, is disabled or opens a submenu.
func (j *Injector) ChooseMenuBarItem(w *Window, path ...string) bool {
	if r, ok := w.impl.(backend.MenuBarReader); ok {
		return r.ChooseMenuBarItem(path)
	}
	return w.chooseGlobalMenuItem(path)
}
