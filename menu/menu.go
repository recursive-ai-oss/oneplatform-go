// Package menu describes menus: the context menu and menu bar of a window, the
// menu of a tray icon and the desktop's global menu take the same items.
//
// Everything here is plain data and safe to share once it is no longer changed.
package menu

// Kind says how an [Item] behaves.
type Kind uint8

// The kinds of item.
const (
	// Normal is an item that can be chosen, or one that opens a submenu when
	// it has children. It is the zero value.
	Normal Kind = iota
	// Check is an item with a check mark, shown when Checked.
	Check
	// Radio is a check item drawn as one of a group of choices where the
	// system draws that differently.
	Radio
	// Separator is a dividing line; the other fields are ignored.
	Separator
)

// Item is one entry of a menu.
type Item struct {
	// ID is what a choice reports. Items that can be chosen need one, unique
	// in their menu; separators and submenus need none. A tray host keeps the
	// identity of items whose ID is unchanged.
	ID string
	// Label is the text. A single & marks the letter after it as the mnemonic
	// and && is a literal &; where a system shows no mnemonics the marker is
	// removed.
	Label string
	// Shortcut is a key combination such as "Ctrl+Shift+S", in the spelling
	// [ParseAccelerator] reads, shown beside the label. A window's menu bar
	// also runs the item when it is pressed; context and tray menus only show
	// it. Text that cannot be read is not shown.
	Shortcut string
	// Icon is a themed icon name shown beside the label by the Linux tray and
	// global menu and by macOS; other menus ignore it.
	Icon string
	// Kind is the item's behaviour.
	Kind Kind
	// Checked is the state of a [Check] or [Radio] item. Menus do not change
	// it when the item is chosen: the program sets the menu again.
	Checked bool
	// Disabled greys the item out; it cannot be chosen and its shortcut does
	// nothing.
	Disabled bool
	// Hidden leaves the item out of the menu shown.
	Hidden bool
	// Children are the entries of a submenu, at most 8 deep. An item with
	// children is not itself chosen.
	Children []Item
}

// Menu is one menu of a menu bar.
type Menu struct {
	// Title is the text on the bar, with the same & markers as [Item.Label].
	Title string
	// Items are the menu's entries.
	Items []Item
}
