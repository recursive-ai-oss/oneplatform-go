package atspi

import (
	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// AT-SPI2 Role enumeration values used by the mapping: the numbering of
// AtspiRole in at-spi2-core's atspi-constants.h and of the org.a11y.atspi
// Role enumeration (GetRole returns these numbers; screen readers branch on
// them). The values were read from the Atspi-2.0 typelib of at-spi2-core
// 2.60.0, where ATSPI_ROLE_PUSH_BUTTON is exposed as Role.BUTTON (43); see
// TestRoleNumbers.
const (
	roleAlert        = 2
	roleCheckBox     = 7
	roleCheckMenu    = 8
	roleColumnHeader = 10
	roleComboBox     = 11
	roleDialog       = 16
	roleFrame        = 23
	roleImage        = 27
	roleLink         = 88
	roleList         = 31
	roleListItem     = 32
	roleMenu         = 33
	roleMenuBar      = 34
	roleMenuItem     = 35
	rolePageTab      = 37
	rolePageTabList  = 38
	rolePanel        = 39
	rolePasswordText = 40
	roleProgressBar  = 42
	rolePushButton   = 43
	roleRadioButton  = 44
	roleRadioMenu    = 45
	roleRowHeader    = 47
	roleScrollBar    = 48
	roleScrollPane   = 49
	roleSeparator    = 50
	roleSlider       = 51
	roleSpinButton   = 52
	roleStatusBar    = 54
	roleTable        = 55
	roleTableCell    = 56
	roleToggleButton = 62
	roleToolBar      = 63
	roleToolTip      = 64
	roleTree         = 65
	roleParagraph    = 73
	roleApplication  = 75
	roleEntry        = 79
	roleDocFrame     = 82
	roleHeading      = 83
	roleSection      = 85
	roleForm         = 87
	roleTableRow     = 90
	roleTreeItem     = 91
	roleDocumentWeb  = 95
	roleListBox      = 98
	roleNotification = 101
	roleLevelBar     = 103
	roleArticle      = 109
	roleLandmark     = 110
	roleStatic       = 116
)

type roleInfo struct {
	num  uint32
	name string // GetRoleName: the enumeration's name, lower case with spaces
	aria string // the WAI-ARIA role, exposed as the xml-roles attribute
}

var roleNameOf = map[uint32]string{
	roleAlert: "alert", roleCheckBox: "check box", roleCheckMenu: "check menu item", roleColumnHeader: "column header",
	roleComboBox: "combo box", roleDialog: "dialog", roleFrame: "frame", roleImage: "image", roleLink: "link",
	roleList: "list", roleListItem: "list item", roleMenu: "menu", roleMenuBar: "menu bar", roleMenuItem: "menu item",
	rolePageTab: "page tab", rolePageTabList: "page tab list", rolePanel: "panel", rolePasswordText: "password text",
	roleProgressBar: "progress bar", rolePushButton: "push button", roleRadioButton: "radio button",
	roleRadioMenu: "radio menu item", roleRowHeader: "row header", roleScrollBar: "scroll bar",
	roleScrollPane: "scroll pane", roleSeparator: "separator", roleSlider: "slider", roleSpinButton: "spin button",
	roleStatusBar: "status bar", roleTable: "table", roleTableCell: "table cell", roleToggleButton: "toggle button",
	roleToolBar: "tool bar", roleToolTip: "tool tip", roleTree: "tree", roleParagraph: "paragraph",
	roleApplication: "application", roleEntry: "entry", roleDocFrame: "document frame", roleHeading: "heading",
	roleSection: "section", roleForm: "form", roleTableRow: "table row", roleTreeItem: "tree item",
	roleDocumentWeb: "document web", roleListBox: "list box", roleNotification: "notification",
	roleLevelBar: "level bar", roleArticle: "article", roleLandmark: "landmark", roleStatic: "static",
}

// roleMap is the Core-AAM 1.2 mapping of each role onto AT-SPI2 roles. Where
// Core-AAM names an ATK role, the AT-SPI2 role of the same name is used.
var roleMap = [...]struct {
	num  uint32
	aria string
}{
	a11y.RoleGeneric:          {roleSection, "generic"},
	a11y.RoleGroup:            {rolePanel, "group"},
	a11y.RoleDocument:         {roleDocFrame, "document"},
	a11y.RoleArticle:          {roleArticle, "article"},
	a11y.RoleParagraph:        {roleParagraph, "paragraph"},
	a11y.RoleStaticText:       {roleStatic, "text"},
	a11y.RoleHeading:          {roleHeading, "heading"},
	a11y.RoleLink:             {roleLink, "link"},
	a11y.RoleImage:            {roleImage, "img"},
	a11y.RoleButton:           {rolePushButton, "button"},
	a11y.RoleToggleButton:     {roleToggleButton, "button"},
	a11y.RoleMenuButton:       {rolePushButton, "button"},
	a11y.RoleCheckBox:         {roleCheckBox, "checkbox"},
	a11y.RoleSwitch:           {roleToggleButton, "switch"},
	a11y.RoleRadioButton:      {roleRadioButton, "radio"},
	a11y.RoleRadioGroup:       {rolePanel, "radiogroup"},
	a11y.RoleTextField:        {roleEntry, "textbox"},
	a11y.RoleTextArea:         {roleEntry, "textbox"},
	a11y.RoleSearchField:      {roleEntry, "searchbox"},
	a11y.RoleComboBox:         {roleComboBox, "combobox"},
	a11y.RoleListBox:          {roleListBox, "listbox"},
	a11y.RoleOption:           {roleListItem, "option"},
	a11y.RoleList:             {roleList, "list"},
	a11y.RoleListItem:         {roleListItem, "listitem"},
	a11y.RoleMenu:             {roleMenu, "menu"},
	a11y.RoleMenuBar:          {roleMenuBar, "menubar"},
	a11y.RoleMenuItem:         {roleMenuItem, "menuitem"},
	a11y.RoleMenuItemCheckBox: {roleCheckMenu, "menuitemcheckbox"},
	a11y.RoleMenuItemRadio:    {roleRadioMenu, "menuitemradio"},
	a11y.RoleSlider:           {roleSlider, "slider"},
	a11y.RoleSpinButton:       {roleSpinButton, "spinbutton"},
	a11y.RoleProgressBar:      {roleProgressBar, "progressbar"},
	a11y.RoleMeter:            {roleLevelBar, "meter"},
	a11y.RoleTab:              {rolePageTab, "tab"},
	a11y.RoleTabList:          {rolePageTabList, "tablist"},
	a11y.RoleTabPanel:         {roleScrollPane, "tabpanel"},
	a11y.RoleTable:            {roleTable, "table"},
	a11y.RoleRow:              {roleTableRow, "row"},
	a11y.RoleCell:             {roleTableCell, "cell"},
	a11y.RoleColumnHeader:     {roleColumnHeader, "columnheader"},
	a11y.RoleRowHeader:        {roleRowHeader, "rowheader"},
	a11y.RoleTree:             {roleTree, "tree"},
	a11y.RoleTreeItem:         {roleTreeItem, "treeitem"},
	a11y.RoleToolbar:          {roleToolBar, "toolbar"},
	a11y.RoleSeparator:        {roleSeparator, "separator"},
	a11y.RoleScrollBar:        {roleScrollBar, "scrollbar"},
	a11y.RoleTooltip:          {roleToolTip, "tooltip"},
	a11y.RoleDialog:           {roleDialog, "dialog"},
	a11y.RoleAlertDialog:      {roleAlert, "alertdialog"},
	a11y.RoleAlert:            {roleNotification, "alert"},
	a11y.RoleStatus:           {roleStatusBar, "status"},
	a11y.RoleNavigation:       {roleLandmark, "navigation"},
	a11y.RoleMain:             {roleLandmark, "main"},
	a11y.RoleBanner:           {roleLandmark, "banner"},
	a11y.RoleContentInfo:      {roleLandmark, "contentinfo"},
	a11y.RoleComplementary:    {roleLandmark, "complementary"},
	a11y.RoleRegion:           {roleLandmark, "region"},
	a11y.RoleSearch:           {roleLandmark, "search"},
	a11y.RoleForm:             {roleForm, "form"},
	a11y.RoleRowGroup:         {rolePanel, "rowgroup"},
}

func isTextRole(r a11y.Role) bool {
	return r == a11y.RoleTextField || r == a11y.RoleTextArea || r == a11y.RoleSearchField
}

// roleOf maps a node to its AT-SPI2 role. A password field is a password text.
func roleOf(n *a11y.Node) roleInfo {
	if !n.Role.Valid() {
		return roleInfo{roleSection, roleNameOf[roleSection], "generic"}
	}
	m := roleMap[n.Role]
	if m.num == roleEntry && n.States.Has(a11y.StatePassword) {
		m.num = rolePasswordText
	}
	return roleInfo{m.num, roleNameOf[m.num], m.aria}
}

// AT-SPI2 StateType bit positions (org.a11y.atspi.StateType).
const (
	stBusy          = 3
	stChecked       = 4
	stCollapsed     = 5
	stDefunct       = 6
	stEditable      = 7
	stEnabled       = 8
	stExpandable    = 9
	stExpanded      = 10
	stFocusable     = 11
	stFocused       = 12
	stHorizontal    = 14
	stModal         = 16
	stMultiLine     = 17
	stMultiSelect   = 18
	stOpaque        = 19
	stPressed       = 20
	stResizable     = 21
	stSelectable    = 22
	stSelected      = 23
	stSensitive     = 24
	stShowing       = 25
	stSingleLine    = 26
	stVertical      = 29
	stVisible       = 30
	stIndeterminate = 32
	stRequired      = 33
	stInvalidEntry  = 36
	stCheckable     = 41
	stHasPopup      = 42
	stReadOnly      = 43
	stActive        = 1
)

// stateNames are the StateType names events carry as their detail.
var stateNames = [...]string{"invalid", "active", "armed", "busy", "checked", "collapsed", "defunct", "editable",
	"enabled", "expandable", "expanded", "focusable", "focused", "has-tooltip", "horizontal", "iconified", "modal",
	"multi-line", "multiselectable", "opaque", "pressed", "resizable", "selectable", "selected", "sensitive",
	"showing", "single-line", "stale", "transient", "vertical", "visible", "manages-descendants", "indeterminate",
	"required", "truncated", "animated", "invalid-entry", "supports-autocompletion", "selectable-text", "is-default",
	"visited", "checkable", "has-popup", "read-only"}

func bit(n int) uint64 { return 1 << uint(n) }

// stateBits maps a node's flags to the AT-SPI2 state set; focused says the
// provider reports the node as the focused one.
func stateBits(n *a11y.Node, focused bool) uint64 {
	var b uint64 = bit(stShowing) | bit(stVisible) | bit(stOpaque)
	if !n.States.Has(a11y.StateDisabled) {
		b |= bit(stEnabled) | bit(stSensitive)
	}
	if n.States.Has(a11y.StateFocusable) {
		b |= bit(stFocusable)
	}
	if n.States.Has(a11y.StateFocused) || focused {
		b |= bit(stFocused)
	}
	if n.States.Has(a11y.StateSelected) {
		b |= bit(stSelected)
	}
	if n.States.Has(a11y.StateSelectable) {
		b |= bit(stSelectable)
	}
	if n.States.Has(a11y.StateChecked) {
		b |= bit(stChecked)
		if n.Role == a11y.RoleToggleButton {
			b |= bit(stPressed)
		}
	}
	if n.States.Has(a11y.StateMixed) {
		b |= bit(stIndeterminate)
	}
	switch n.Role {
	case a11y.RoleCheckBox, a11y.RoleSwitch, a11y.RoleToggleButton, a11y.RoleMenuItemCheckBox,
		a11y.RoleMenuItemRadio, a11y.RoleRadioButton:
		b |= bit(stCheckable)
	case a11y.RoleMenuButton:
		b |= bit(stHasPopup)
	}
	if n.States.Has(a11y.StateHasPopup) {
		b |= bit(stHasPopup)
	}
	if n.States.Has(a11y.StateHorizontal) {
		b |= bit(stHorizontal)
	}
	if n.States.Has(a11y.StateVertical) {
		b |= bit(stVertical)
	}
	if a11ytree.Multiselectable(n) {
		b |= bit(stMultiSelect)
	}
	if n.States.Has(a11y.StateExpandable) {
		b |= bit(stExpandable)
		if n.States.Has(a11y.StateExpanded) {
			b |= bit(stExpanded)
		} else {
			b |= bit(stCollapsed)
		}
	} else if n.States.Has(a11y.StateExpanded) {
		b |= bit(stExpanded)
	}
	if n.States.Has(a11y.StateRequired) {
		b |= bit(stRequired)
	}
	if n.States.Has(a11y.StateInvalid) {
		b |= bit(stInvalidEntry)
	}
	if n.States.Has(a11y.StateBusy) {
		b |= bit(stBusy)
	}
	if n.States.Has(a11y.StateModal) {
		b |= bit(stModal)
	}
	if n.States.Has(a11y.StateReadOnly) {
		b |= bit(stReadOnly)
	}
	if isTextRole(n.Role) || n.Role == a11y.RoleComboBox {
		if !n.States.Has(a11y.StateReadOnly) {
			b |= bit(stEditable)
		}
		if n.States.Has(a11y.StateMultiline) || n.Role == a11y.RoleTextArea {
			b |= bit(stMultiLine)
		} else {
			b |= bit(stSingleLine)
		}
	} else if n.States.Has(a11y.StateMultiline) {
		b |= bit(stMultiLine)
	}
	return b
}
