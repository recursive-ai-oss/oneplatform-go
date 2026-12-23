package shell

import (
	"context"

	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
)

// What only some systems have. Elsewhere, and on a [StandIn], each answers as
// documented on the method.

type popupMenus interface {
	PopUpMenu(context.Context, placement.Point, []menu.Item) (string, error)
}

type openRequests interface{ OpenEvents() <-chan Activation }

type menuBarReader interface {
	MenuBar() []menu.Menu
	ChooseMenuBarItem(path ...string) bool
}

type filePanels interface {
	PanelOpen() bool
	EndPanel(accept bool) bool
}

// PopUpMenu shows items as a menu with its corner at the desktop position at,
// with no window of the program's needed, and returns the chosen item's ID, or
// [ErrCanceled]. macOS only; elsewhere the error is an [*UnavailableError],
// and a program with a window uses Window.ShowContextMenu.
func (d *Desktop) PopUpMenu(ctx context.Context, at placement.Point, items []menu.Item) (string, error) {
	if p, ok := d.native.(popupMenus); ok {
		return p.PopUpMenu(ctx, at, items)
	}
	return "", &UnavailableError{Service: "a menu without a window", Requirement: "macOS; use Window.ShowContextMenu"}
}

// OpenEvents returns the channel of addresses and files the system asks the
// running application to open, on systems that ask the application rather than
// start it again: macOS. Treat the addresses as untrusted input. Elsewhere the
// error is an [*UnavailableError]; see [SingleInstance] for those systems.
func (d *Desktop) OpenEvents() (<-chan Activation, error) {
	if o, ok := d.native.(openRequests); ok {
		return o.OpenEvents(), nil
	}
	return nil, &UnavailableError{Service: "open requests", Requirement: "macOS"}
}

// MenuBar returns the menus on the system menu bar as they are now, the
// application menu first; the items carry no IDs. It is for tests and tools
// that inspect what is shown. macOS only; nil elsewhere.
func (d *Desktop) MenuBar() []menu.Menu {
	if m, ok := d.native.(menuBarReader); ok {
		return m.MenuBar()
	}
	return nil
}

// ChooseMenuBarItem performs the enabled item of the system menu bar at path (the
// menu's title, then a label per level), as a click would, and reports whether
// there is one. It is for tests and tools. macOS only; false elsewhere.
func (d *Desktop) ChooseMenuBarItem(path ...string) bool {
	m, ok := d.native.(menuBarReader)
	return ok && m.ChooseMenuBarItem(path...)
}

// PanelOpen reports whether a file panel of this Desktop is on the screen. It
// is for tests that drive real dialogs. macOS only; false elsewhere.
func (d *Desktop) PanelOpen() bool {
	p, ok := d.native.(filePanels)
	return ok && p.PanelOpen()
}

// EndPanel presses the accept or cancel button of the open file panel and
// reports whether there was one. It is for tests. macOS only; false elsewhere.
func (d *Desktop) EndPanel(accept bool) bool {
	p, ok := d.native.(filePanels)
	return ok && p.EndPanel(accept)
}
