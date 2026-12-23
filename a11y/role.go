package a11y

import "strings"

// Role is what a node is: the WAI-ARIA 1.2 role it models. The zero value is
// [RoleGeneric], a node without semantics.
type Role uint8

// The roles. Their order is part of the API only through [Role.String].
const (
	// RoleGeneric is a node without semantics (ARIA generic).
	RoleGeneric Role = iota
	// RoleGroup is a set of related nodes (group).
	RoleGroup
	// RoleDocument is a document's content (document).
	RoleDocument
	// RoleArticle is a self-contained composition (article).
	RoleArticle
	// RoleParagraph is a paragraph of text (paragraph).
	RoleParagraph
	// RoleStaticText is text that is not interactive (text).
	RoleStaticText
	// RoleHeading is a heading; [Node.Level] says which (heading).
	RoleHeading
	// RoleLink is a hyperlink (link).
	RoleLink
	// RoleImage is an image (img).
	RoleImage
	// RoleButton is a push button (button).
	RoleButton
	// RoleToggleButton is a button with an on and off state (button with aria-pressed).
	RoleToggleButton
	// RoleMenuButton is a button that opens a menu (button with aria-haspopup).
	RoleMenuButton
	// RoleCheckBox is a check box (checkbox).
	RoleCheckBox
	// RoleSwitch is an on and off switch (switch).
	RoleSwitch
	// RoleRadioButton is a radio button (radio).
	RoleRadioButton
	// RoleRadioGroup is a set of radio buttons (radiogroup).
	RoleRadioGroup
	// RoleTextField is a single-line text field (textbox).
	RoleTextField
	// RoleTextArea is a multi-line text field (textbox with aria-multiline).
	RoleTextArea
	// RoleSearchField is a text field for search (searchbox).
	RoleSearchField
	// RoleComboBox is a text field with a popup of choices (combobox).
	RoleComboBox
	// RoleListBox is a list of selectable options (listbox).
	RoleListBox
	// RoleOption is an item of a list box (option).
	RoleOption
	// RoleList is a list (list).
	RoleList
	// RoleListItem is an item of a list (listitem).
	RoleListItem
	// RoleMenu is a menu (menu).
	RoleMenu
	// RoleMenuBar is a menu bar (menubar).
	RoleMenuBar
	// RoleMenuItem is an item of a menu (menuitem).
	RoleMenuItem
	// RoleMenuItemCheckBox is a checkable menu item (menuitemcheckbox).
	RoleMenuItemCheckBox
	// RoleMenuItemRadio is a radio menu item (menuitemradio).
	RoleMenuItemRadio
	// RoleSlider is a slider (slider).
	RoleSlider
	// RoleSpinButton is a number field with steppers (spinbutton).
	RoleSpinButton
	// RoleProgressBar is a progress indicator (progressbar).
	RoleProgressBar
	// RoleMeter is a gauge over a known range (meter).
	RoleMeter
	// RoleTab is a tab (tab).
	RoleTab
	// RoleTabList is the row of tabs (tablist).
	RoleTabList
	// RoleTabPanel is the content a tab shows (tabpanel).
	RoleTabPanel
	// RoleTable is a table (table).
	RoleTable
	// RoleRow is a table row (row).
	RoleRow
	// RoleCell is a table cell (cell).
	RoleCell
	// RoleColumnHeader is a column's header cell (columnheader).
	RoleColumnHeader
	// RoleRowHeader is a row's header cell (rowheader).
	RoleRowHeader
	// RoleTree is a tree (tree).
	RoleTree
	// RoleTreeItem is an item of a tree (treeitem).
	RoleTreeItem
	// RoleToolbar is a tool bar (toolbar).
	RoleToolbar
	// RoleSeparator is a divider (separator).
	RoleSeparator
	// RoleScrollBar is a scroll bar (scrollbar).
	RoleScrollBar
	// RoleTooltip is a tool tip (tooltip).
	RoleTooltip
	// RoleDialog is a dialog window (dialog).
	RoleDialog
	// RoleAlertDialog is a dialog that needs an answer (alertdialog).
	RoleAlertDialog
	// RoleAlert is an important, time-sensitive message (alert).
	RoleAlert
	// RoleStatus is a status message (status).
	RoleStatus
	// RoleNavigation is a navigation landmark (navigation).
	RoleNavigation
	// RoleMain is the main-content landmark (main).
	RoleMain
	// RoleBanner is the banner landmark (banner).
	RoleBanner
	// RoleContentInfo is the content-information landmark (contentinfo).
	RoleContentInfo
	// RoleComplementary is a complementary landmark (complementary).
	RoleComplementary
	// RoleRegion is a named region landmark (region).
	RoleRegion
	// RoleSearch is a search landmark (search).
	RoleSearch
	// RoleForm is a form (form).
	RoleForm
	// RoleRowGroup is a table's header, body or footer (rowgroup).
	RoleRowGroup
	roleCount
)

var roleNames = [roleCount]string{
	"Generic", "Group", "Document", "Article", "Paragraph", "StaticText", "Heading", "Link", "Image", "Button",
	"ToggleButton", "MenuButton", "CheckBox", "Switch", "RadioButton", "RadioGroup", "TextField", "TextArea",
	"SearchField", "ComboBox", "ListBox", "Option", "List", "ListItem", "Menu", "MenuBar", "MenuItem",
	"MenuItemCheckBox", "MenuItemRadio", "Slider", "SpinButton", "ProgressBar", "Meter", "Tab", "TabList",
	"TabPanel", "Table", "Row", "Cell", "ColumnHeader", "RowHeader", "Tree", "TreeItem", "Toolbar", "Separator",
	"ScrollBar", "Tooltip", "Dialog", "AlertDialog", "Alert", "Status", "Navigation", "Main", "Banner",
	"ContentInfo", "Complementary", "Region", "Search", "Form", "RowGroup",
}

// Valid reports whether r is one of the defined roles.
func (r Role) Valid() bool { return r < roleCount }

// String returns the role's name, such as "Button"; an undefined role is
// "Role(n)".
func (r Role) String() string {
	if r < roleCount {
		return roleNames[r]
	}
	return "Role(" + itoa(int(r)) + ")"
}

// ParseRole returns the role named s, matched exactly as [Role.String] spells
// it.
func ParseRole(s string) (Role, bool) {
	for i, n := range roleNames {
		if n == s {
			return Role(i), true
		}
	}
	return RoleGeneric, false
}

// Roles returns every defined role in declaration order.
func Roles() []Role {
	out := make([]Role, roleCount)
	for i := range out {
		out[i] = Role(i)
	}
	return out
}

// States is a set of state flags of a node. The zero value is no flags.
type States uint32

// The state flags.
const (
	// StateFocusable means the node can take keyboard focus.
	StateFocusable States = 1 << iota
	// StateFocused means the node has keyboard focus.
	StateFocused
	// StateSelected means the node is selected in its container.
	StateSelected
	// StateChecked means a check box, switch or toggle is on.
	StateChecked
	// StateMixed means a check box is neither on nor off.
	StateMixed
	// StateExpandable means the node can be expanded or collapsed.
	StateExpandable
	// StateExpanded means an expandable node is expanded.
	StateExpanded
	// StateDisabled means the node does not accept input.
	StateDisabled
	// StateReadOnly means the node's value can be read but not edited.
	StateReadOnly
	// StateRequired means the node needs a value.
	StateRequired
	// StateInvalid means the node's value is not acceptable.
	StateInvalid
	// StateBusy means the node is being updated.
	StateBusy
	// StateMultiline means a text node holds several lines.
	StateMultiline
	// StatePassword means a text node hides what it holds.
	StatePassword
	// StateModal means the node blocks the rest of the window.
	StateModal
	// StateSelectable means the node can be selected.
	StateSelectable
	// StateHasPopup means activating or typing in the node opens a popup such
	// as a menu or a list (aria-haspopup).
	StateHasPopup
	// StateHorizontal and StateVertical say which way a slider, scroll bar,
	// separator, list or toolbar runs; neither means it is not known or does
	// not matter.
	StateHorizontal
	StateVertical
)

var stateNames = [...]string{"Focusable", "Focused", "Selected", "Checked", "Mixed", "Expandable", "Expanded",
	"Disabled", "ReadOnly", "Required", "Invalid", "Busy", "Multiline", "Password", "Modal", "Selectable",
	"HasPopup", "Horizontal", "Vertical"}

// Has reports whether every flag of f is set in s.
func (s States) Has(f States) bool { return s&f == f }

// Names returns the names of the set flags in declaration order.
func (s States) Names() []string {
	out := []string{}
	for i, n := range stateNames {
		if s&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

// String joins the set flags' names with "|"; the empty set is "0".
func (s States) String() string {
	if s == 0 {
		return "0"
	}
	return strings.Join(s.Names(), "|")
}

// ParseStates returns the flags named, each spelled as [States.Names] does.
// It reports false for an unknown name.
func ParseStates(names ...string) (States, bool) {
	var s States
	for _, n := range names {
		found := false
		for i, m := range stateNames {
			if m == n {
				s |= 1 << i
				found = true
				break
			}
		}
		if !found {
			return s, false
		}
	}
	return s, true
}

// Action is something an assistive technology can ask a node to do.
type Action uint8

// The actions.
const (
	// ActionPress activates the node: click a button, follow a link.
	ActionPress Action = iota
	// ActionFocus moves keyboard focus to the node.
	ActionFocus
	// ActionIncrement raises a range node's value by one step.
	ActionIncrement
	// ActionDecrement lowers a range node's value by one step.
	ActionDecrement
	// ActionSetValue sets the node's value; the request carries it in [ActionArgs].
	ActionSetValue
	// ActionExpand expands the node.
	ActionExpand
	// ActionCollapse collapses the node.
	ActionCollapse
	// ActionSetSelection sets the selected text range; the request carries it in [ActionArgs].
	ActionSetSelection
	// ActionScrollIntoView scrolls whatever holds the node until it shows. A
	// node lists it where there is something to scroll.
	ActionScrollIntoView
	actionCount
)

var actionNames = [actionCount]string{"Press", "Focus", "Increment", "Decrement", "SetValue", "Expand", "Collapse", "SetSelection", "ScrollIntoView"}

// String returns the action's name, such as "Press".
func (a Action) String() string {
	if a < actionCount {
		return actionNames[a]
	}
	return "Action(" + itoa(int(a)) + ")"
}

// ParseAction returns the action named s.
func ParseAction(s string) (Action, bool) {
	for i, n := range actionNames {
		if n == s {
			return Action(i), true
		}
	}
	return ActionPress, false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
