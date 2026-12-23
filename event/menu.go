package event

import "strconv"

// ContextMenuClosed ends the menu opened by Window.ShowContextMenu. ID is the
// chosen item's, or empty when the menu was dismissed: Escape, a click
// elsewhere, the window closing or Window.DismissContextMenu.
type ContextMenuClosed struct {
	Target
	ID string
}

// Kind returns "context-menu-closed".
func (ContextMenuClosed) Kind() string { return "context-menu-closed" }

// EditAction is one entry of a text edit menu: a standard action, or one of
// the program's own, numbered from EditCustom.
type EditAction int

// The standard actions of a text edit menu. The system words them; the
// program carries them out.
const (
	EditCut EditAction = iota + 1
	EditCopy
	EditPaste
	EditSelectAll
	EditShare
	EditLookUp

	// EditCustom is the first number of the program's own actions.
	EditCustom EditAction = 100
)

var editNames = [...]string{EditCut: "Cut", EditCopy: "Copy", EditPaste: "Paste", EditSelectAll: "SelectAll", EditShare: "Share", EditLookUp: "LookUp"}

// String returns the action's name, such as "SelectAll", or "Custom(100)".
func (a EditAction) String() string {
	switch {
	case a >= EditCut && a <= EditLookUp:
		return editNames[a]
	case a >= EditCustom:
		return "Custom(" + strconv.Itoa(int(a)) + ")"
	}
	return "EditAction(" + strconv.Itoa(int(a)) + ")"
}

// EditMenuChosen is a pick from the menu of Window.ShowEditMenu; the menu has
// closed.
type EditMenuChosen struct {
	Target
	Action EditAction
}

// Kind returns "edit-menu-chosen".
func (EditMenuChosen) Kind() string { return "edit-menu-chosen" }

// EditMenuDismissed is the user closing the text edit menu without a pick.
// Window.HideEditMenu does not raise it.
type EditMenuDismissed struct{ Target }

// Kind returns "edit-menu-dismissed".
func (EditMenuDismissed) Kind() string { return "edit-menu-dismissed" }
