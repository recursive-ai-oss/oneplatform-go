// Package nsaccess is the platform-neutral half of the NSAccessibility bridge:
// how a node of package a11y is described to AppKit, which notifications a
// change raises, and how text offsets convert. It calls no platform API.
//
// Role names follow the macOS column of the Core Accessibility API Mappings
// and are the values of AppKit's NSAccessibility role constants.
package nsaccess

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// Role is the AX role and subrole of a node; Sub is "" when there is none.
type Role struct{ Role, Sub string }

var roles = map[a11y.Role]Role{
	a11y.RoleGeneric:          {"AXGroup", ""},
	a11y.RoleGroup:            {"AXGroup", "AXApplicationGroup"},
	a11y.RoleDocument:         {"AXGroup", "AXDocument"},
	a11y.RoleArticle:          {"AXGroup", "AXDocumentArticle"},
	a11y.RoleParagraph:        {"AXGroup", ""},
	a11y.RoleStaticText:       {"AXStaticText", ""},
	a11y.RoleHeading:          {"AXHeading", ""},
	a11y.RoleLink:             {"AXLink", ""},
	a11y.RoleImage:            {"AXImage", ""},
	a11y.RoleButton:           {"AXButton", ""},
	a11y.RoleToggleButton:     {"AXCheckBox", "AXToggle"},
	a11y.RoleMenuButton:       {"AXPopUpButton", ""},
	a11y.RoleCheckBox:         {"AXCheckBox", ""},
	a11y.RoleSwitch:           {"AXCheckBox", "AXSwitch"},
	a11y.RoleRadioButton:      {"AXRadioButton", ""},
	a11y.RoleRadioGroup:       {"AXRadioGroup", ""},
	a11y.RoleTextField:        {"AXTextField", ""},
	a11y.RoleTextArea:         {"AXTextArea", ""},
	a11y.RoleSearchField:      {"AXTextField", "AXSearchField"},
	a11y.RoleComboBox:         {"AXComboBox", ""},
	a11y.RoleListBox:          {"AXList", ""},
	a11y.RoleOption:           {"AXStaticText", ""},
	a11y.RoleList:             {"AXList", "AXContentList"},
	a11y.RoleListItem:         {"AXGroup", ""},
	a11y.RoleMenu:             {"AXMenu", ""},
	a11y.RoleMenuBar:          {"AXMenuBar", ""},
	a11y.RoleMenuItem:         {"AXMenuItem", ""},
	a11y.RoleMenuItemCheckBox: {"AXMenuItem", ""},
	a11y.RoleMenuItemRadio:    {"AXMenuItem", ""},
	a11y.RoleSlider:           {"AXSlider", ""},
	a11y.RoleSpinButton:       {"AXIncrementor", ""},
	a11y.RoleProgressBar:      {"AXProgressIndicator", ""},
	a11y.RoleMeter:            {"AXLevelIndicator", "AXMeter"},
	a11y.RoleTab:              {"AXRadioButton", "AXTabButton"},
	a11y.RoleTabList:          {"AXTabGroup", ""},
	a11y.RoleTabPanel:         {"AXGroup", "AXTabPanel"},
	a11y.RoleTable:            {"AXTable", ""},
	a11y.RoleRow:              {"AXRow", ""},
	a11y.RoleCell:             {"AXCell", ""},
	a11y.RoleColumnHeader:     {"AXCell", ""},
	a11y.RoleRowHeader:        {"AXCell", ""},
	a11y.RoleTree:             {"AXOutline", ""},
	a11y.RoleTreeItem:         {"AXRow", "AXOutlineRow"},
	a11y.RoleToolbar:          {"AXToolbar", ""},
	a11y.RoleSeparator:        {"AXSplitter", ""},
	a11y.RoleScrollBar:        {"AXScrollBar", ""},
	a11y.RoleTooltip:          {"AXGroup", "AXUserInterfaceTooltip"},
	a11y.RoleDialog:           {"AXGroup", "AXApplicationDialog"},
	a11y.RoleAlertDialog:      {"AXGroup", "AXApplicationAlertDialog"},
	a11y.RoleAlert:            {"AXGroup", "AXApplicationAlert"},
	a11y.RoleStatus:           {"AXGroup", "AXApplicationStatus"},
	a11y.RoleNavigation:       {"AXGroup", "AXLandmarkNavigation"},
	a11y.RoleMain:             {"AXGroup", "AXLandmarkMain"},
	a11y.RoleBanner:           {"AXGroup", "AXLandmarkBanner"},
	a11y.RoleContentInfo:      {"AXGroup", "AXLandmarkContentInfo"},
	a11y.RoleComplementary:    {"AXGroup", "AXLandmarkComplementary"},
	a11y.RoleRegion:           {"AXGroup", "AXLandmarkRegion"},
	a11y.RoleSearch:           {"AXGroup", "AXLandmarkSearch"},
	a11y.RoleForm:             {"AXGroup", "AXLandmarkForm"},
	a11y.RoleRowGroup:         {"AXGroup", ""},
}

// IsPopUp reports whether n is a drop-down list: a combo box that cannot be
// typed into. One that can has text, is an input or textarea element ("tag"),
// or offers to set its selection, and stays a combo box while it is empty.
func IsPopUp(n *a11y.Node) bool {
	return n.Role == a11y.RoleComboBox && n.Text == "" &&
		n.Attributes["tag"] != "input" && n.Attributes["tag"] != "textarea" &&
		!slices.Contains(n.Actions, a11y.ActionSetSelection)
}

// RoleOf returns the AX role of n. A multiline text field is a text area, a
// password field has the secure subrole, a drop-down list is a pop-up button
// and the summary of a details element is a disclosure triangle (HTML-AAM 1.0,
// summary, AXAPI).
func RoleOf(n *a11y.Node) Role {
	if isPlainText(n) {
		return Role{Role: "AXStaticText"}
	}
	r, ok := roles[n.Role]
	if !ok {
		return Role{Role: "AXGroup"}
	}
	if IsPopUp(n) {
		return Role{Role: "AXPopUpButton"}
	}
	if n.States.Has(a11y.StatePassword) && IsText(n) {
		return Role{"AXTextField", "AXSecureTextField"}
	}
	if n.Role == a11y.RoleButton && n.Attributes["tag"] == "summary" {
		return Role{Role: "AXDisclosureTriangle"}
	}
	if n.Role == a11y.RoleTextField && n.States.Has(a11y.StateMultiline) {
		return Role{Role: "AXTextArea"}
	}
	return r
}

// isPlainText reports whether n is a paragraph of nothing but its own text,
// which is read as static text is.
func isPlainText(n *a11y.Node) bool {
	return n.Role == a11y.RoleParagraph && len(n.Children) == 0 && n.Text != "" && n.Text == n.Name
}

// IsReadable reports whether n's text is read by character, word and line: a
// text field's, or static text's.
func IsReadable(n *a11y.Node) bool {
	if IsText(n) {
		return true
	}
	switch n.Role {
	case a11y.RoleStaticText, a11y.RoleParagraph, a11y.RoleHeading:
		return n.Text != ""
	}
	return false
}

// IsText reports whether n is a text field of some kind.
func IsText(n *a11y.Node) bool {
	switch n.Role {
	case a11y.RoleTextField, a11y.RoleTextArea, a11y.RoleSearchField:
		return true
	case a11y.RoleComboBox:
		return !IsPopUp(n)
	}
	return false
}

// Checkable reports whether n's value is an on, off or mixed number.
func Checkable(n *a11y.Node) bool {
	switch n.Role {
	case a11y.RoleCheckBox, a11y.RoleSwitch, a11y.RoleToggleButton, a11y.RoleRadioButton,
		a11y.RoleMenuItemCheckBox, a11y.RoleMenuItemRadio:
		return true
	}
	return false
}

// Label returns the node's AXDescription. Static text has none: its name is
// read as its value, and giving both would have it spoken twice.
func Label(n *a11y.Node) string {
	if n.Role == a11y.RoleStaticText || isPlainText(n) {
		return ""
	}
	return n.Name
}

// ValueKind is the type of an AXValue.
type ValueKind uint8

// The kinds of value.
const (
	NoValue ValueKind = iota
	Integer
	Number
	String
)

// Value is a node's AXValue.
type Value struct {
	Kind ValueKind
	Num  float64
	Str  string
}

func integer(v int) Value { return Value{Kind: Integer, Num: float64(v)} }

func text(s string) Value {
	if s == "" {
		return Value{}
	}
	return Value{Kind: String, Str: s}
}

// ValueOf returns the node's AXValue. Checkable nodes and tabs answer 0, 1 or
// 2 (mixed), ranges their number, text fields their text (bullets for a
// password, so the text itself is never handed out) and headings their level.
func ValueOf(n *a11y.Node) Value {
	switch {
	case n.States.Has(a11y.StatePassword) && IsText(n):
		return text(Mask(n.Text))
	case IsText(n):
		s := n.Text
		if s == "" {
			s = n.Value
		}
		return Value{Kind: String, Str: s}
	case Checkable(n):
		switch {
		case n.States.Has(a11y.StateMixed):
			return integer(2)
		case n.States.Has(a11y.StateChecked),
			n.Role == a11y.RoleRadioButton && n.States.Has(a11y.StateSelected):
			return integer(1)
		}
		return integer(0)
	case n.Role == a11y.RoleTab:
		if n.States.Has(a11y.StateSelected) {
			return integer(1)
		}
		return integer(0)
	case n.HasRange():
		if finite(n.Range.Value) {
			return Value{Kind: Number, Num: n.Range.Value}
		}
		return Value{}
	case n.Role == a11y.RoleHeading && n.Level > 0:
		return integer(n.Level)
	case n.Role == a11y.RoleStaticText || isPlainText(n):
		for _, s := range []string{n.Value, n.Text, n.Name} {
			if s != "" {
				return text(s)
			}
		}
		return Value{}
	}
	if n.Value != "" {
		return text(n.Value)
	}
	// A leaf's text that is also its name would be read twice.
	if n.Text == n.Name {
		return Value{}
	}
	return text(n.Text)
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Mask replaces every character of a password with a bullet.
func Mask(s string) string { return strings.Repeat("\u2022", utf8.RuneCountInString(s)) }

// Text returns the text a client may read from a text field.
func Text(n *a11y.Node) string {
	if n.States.Has(a11y.StatePassword) {
		return Mask(n.Text)
	}
	return n.Text
}

// Allows reports whether a client may use the NSAccessibility method sel on n.
// AppKit advertises attributes, settability and actions from this answer
// (NSAccessibility, isAccessibilitySelectorAllowed:). Methods that apply to
// every node answer true.
func Allows(n *a11y.Node, sel string) bool {
	switch sel {
	case "accessibilityPerformPress":
		return n.HasAction(a11y.ActionPress)
	case "accessibilityPerformIncrement":
		return n.HasAction(a11y.ActionIncrement)
	case "accessibilityPerformDecrement":
		return n.HasAction(a11y.ActionDecrement)
	case "setAccessibilityValue:":
		return n.HasAction(a11y.ActionSetValue)
	case "setAccessibilityFocused:":
		return n.HasAction(a11y.ActionFocus) || n.States.Has(a11y.StateFocusable)
	case "setAccessibilityExpanded:", "setAccessibilityDisclosed:":
		return n.HasAction(a11y.ActionExpand) || n.HasAction(a11y.ActionCollapse)
	case "setAccessibilitySelectedTextRange:":
		return IsText(n) && n.HasAction(a11y.ActionSetSelection)
	case "isAccessibilityExpanded":
		return n.States.Has(a11y.StateExpandable) || n.States.Has(a11y.StateExpanded)
	case "isAccessibilityDisclosed", "accessibilityDisclosureLevel":
		return n.Role == a11y.RoleTreeItem
	case "isAccessibilitySelected":
		if n.States.Has(a11y.StateSelectable) || n.States.Has(a11y.StateSelected) {
			return true
		}
		switch n.Role {
		case a11y.RoleTab, a11y.RoleOption, a11y.RoleRow, a11y.RoleTreeItem:
			return true
		}
		return false
	case "accessibilityMinValue", "accessibilityMaxValue":
		return n.HasRange()
	case "accessibilityValueDescription":
		return n.HasRange() && n.Value != ""
	case "accessibilityNumberOfCharacters", "accessibilitySelectedText", "accessibilitySelectedTextRange",
		"accessibilitySelectedTextRanges", "accessibilityVisibleCharacterRange", "accessibilityInsertionPointLineNumber",
		"accessibilityStringForRange:", "accessibilityLineForIndex:", "accessibilityRangeForLine:",
		"accessibilityRangeForIndex:", "accessibilityFrameForRange:":
		return IsReadable(n)
	case "accessibilityRows", "accessibilityVisibleRows", "accessibilitySelectedRows":
		return n.Role == a11y.RoleTable || n.Role == a11y.RoleTree
	case "accessibilityColumns", "accessibilityRowCount", "accessibilityColumnCount":
		return n.Role == a11y.RoleTable
	case "accessibilityIndex":
		return n.Role == a11y.RoleRow || n.Role == a11y.RoleTreeItem
	case "accessibilityRowIndexRange", "accessibilityColumnIndexRange":
		return IsCell(n.Role)
	case "accessibilitySelectedChildren":
		switch n.Role {
		case a11y.RoleList, a11y.RoleListBox, a11y.RoleTabList, a11y.RoleMenu, a11y.RoleMenuBar,
			a11y.RoleTable, a11y.RoleTree:
			return true
		}
		return false
	case "accessibilityTabs":
		return n.Role == a11y.RoleTabList
	case "setAccessibilitySelectedChildren:", "setAccessibilitySelectedRows:":
		return a11ytree.IsSelectionContainer(n.Role) && a11ytree.Multiselectable(n)
	case "accessibilityPlaceholderValue":
		return n.Placeholder != ""
	case "accessibilityTitleUIElement":
		return len(a11ytree.Targets(n, a11y.RelationLabelledBy)) > 0
	case "accessibilityLinkedUIElements":
		return len(Linked(n)) > 0
	case "accessibilityOrientation":
		if n.States.Has(a11y.StateHorizontal) || n.States.Has(a11y.StateVertical) {
			return true
		}
		switch n.Role {
		case a11y.RoleSlider, a11y.RoleScrollBar, a11y.RoleSeparator:
			return true
		}
		return false
	}
	return true
}

// IsCell reports whether r is a table cell of some kind.
func IsCell(r a11y.Role) bool {
	return r == a11y.RoleCell || r == a11y.RoleColumnHeader || r == a11y.RoleRowHeader
}

// Linked are the nodes AXLinkedUIElements names: what a node controls and
// where reading goes on (Core-AAM 1.2, aria-controls and aria-flowto).
func Linked(n *a11y.Node) []a11y.NodeID {
	return slices.Concat(a11ytree.Targets(n, a11y.RelationControls), a11ytree.Targets(n, a11y.RelationFlowsTo))
}

// Orientation is the NSAccessibilityOrientation of a node: vertical 1,
// horizontal 2. A node that says neither is read from its shape.
func Orientation(n *a11y.Node) int {
	switch {
	case n.States.Has(a11y.StateVertical):
		return 1
	case n.States.Has(a11y.StateHorizontal), n.Bounds.Width >= n.Bounds.Height:
		return 2
	}
	return 1
}

// Extra is an attribute of the AXAPI column of Core-AAM 1.2 that the
// NSAccessibility protocol has no method for: clients read it by name through
// accessibilityAttributeValue:.
type Extra struct {
	Name  string
	Value Value
	// Elements are the nodes an attribute that lists elements names.
	Elements []a11y.NodeID
}

// Extras lists those attributes of a node.
func Extras(n *a11y.Node) []Extra {
	var out []Extra
	text := func(name, v string) {
		if v != "" {
			out = append(out, Extra{Name: name, Value: Value{Kind: String, Str: v}})
		}
	}
	number := func(name string, v int, has bool) {
		if has {
			out = append(out, Extra{Name: name, Value: integer(v)})
		}
	}
	switch n.Live {
	case a11y.LivePolite:
		text("AXARIALive", "polite")
	case a11y.LiveAssertive:
		text("AXARIALive", "assertive")
	}
	number("AXARIAAtomic", 1, n.Attributes["atomic"] == "true")
	text("AXARIARelevant", n.Attributes["relevant"])
	number("AXElementBusy", 1, n.States.Has(a11y.StateBusy))
	text("AXARIACurrent", n.Current)
	number("AXHasPopup", 1, n.States.Has(a11y.StateHasPopup))
	text("AXKeyShortcutsValue", n.Shortcut)
	text("AXLanguage", n.Language)
	number("AXARIAPosInSet", n.PosInSet, n.PosInSet > 0)
	number("AXARIASetSize", n.SetSize, n.SetSize != 0)
	if t := n.Table; t != nil {
		number("AXARIARowCount", t.RowCount, t.RowCount > 0)
		number("AXARIAColumnCount", t.ColumnCount, t.ColumnCount > 0)
		number("AXARIARowIndex", t.RowIndex+1, t.RowIndex >= 0)
		number("AXARIAColumnIndex", t.ColumnIndex+1, t.ColumnIndex >= 0)
	}
	if t := a11ytree.Targets(n, a11y.RelationErrorMessage); len(t) > 0 {
		out = append(out, Extra{Name: "AXErrorMessageElements", Elements: t})
	}
	return out
}
