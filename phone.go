package oneplatform

import (
	"fmt"
	"image"
	"slices"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/placement"
)

// Phones only: the menu a phone shows over a selection of text. On a desktop
// and in a browser [Window.CanShowEditMenu] is false and
// [Window.ShowEditMenu] returns [ErrUnsupported].

// EditItem is an action of the program's own in a text edit menu.
type EditItem struct {
	// Action is the program's number for it, from [event.EditCustom] up.
	Action event.EditAction
	// Label is the text shown.
	Label string
}

// EditMenu is the menu over a selection of text, as phones show it: standard
// actions, then the program's own.
type EditMenu struct {
	// Actions are the standard actions offered; Items are the program's own,
	// shown after them.
	Actions []event.EditAction
	Items   []EditItem
}

// CanShowEditMenu reports whether the system has a floating text edit menu.
// No desktop system or browser does; [WithHeadlessMenus] gives headless
// windows one for tests.
func (w *Window) CanShowEditMenu() bool {
	m, ok := w.impl.(backend.EditMenuer)
	return ok && m.EditMenuSupported()
}

// ShowEditMenu shows m by the selection at anchor, in the coordinates of
// pointer events, or moves and changes the menu already showing. A pick is
// [event.EditMenuChosen]; closing it otherwise is [event.EditMenuDismissed].
// The error is [ErrUnsupported] where [Window.CanShowEditMenu] is false, or
// [ErrInvalidMenu].
func (w *Window) ShowEditMenu(m EditMenu, anchor placement.Rect) error {
	if w.closed {
		return ErrClosed
	}
	if !w.CanShowEditMenu() {
		return ErrUnsupported
	}
	if len(m.Actions)+len(m.Items) == 0 || len(m.Actions)+len(m.Items) > maxMenuItems {
		return fmt.Errorf("%w: no actions, or too many", ErrInvalidMenu)
	}
	seen := map[event.EditAction]bool{}
	for _, a := range m.Actions {
		if a < event.EditCut || a > event.EditLookUp || seen[a] {
			return fmt.Errorf("%w: %v is not a standard action, or is listed twice", ErrInvalidMenu, a)
		}
		seen[a] = true
	}
	for _, it := range m.Items {
		if it.Action < event.EditCustom || it.Label == "" || seen[it.Action] {
			return fmt.Errorf("%w: an item needs a label and a number of its own from %d", ErrInvalidMenu, event.EditCustom)
		}
		seen[it.Action] = true
	}
	if err := w.impl.(backend.EditMenuer).ShowEditMenu(image.Rect(anchor.X, anchor.Y, anchor.Right(), anchor.Bottom())); err != nil {
		return err
	}
	w.edit = &EditMenu{Actions: slices.Clone(m.Actions), Items: slices.Clone(m.Items)}
	return nil
}

// HideEditMenu closes the text edit menu without an event.
func (w *Window) HideEditMenu() {
	if w.edit != nil {
		w.edit = nil
		w.impl.(backend.EditMenuer).HideEditMenu()
	}
}
