package uia

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// UI Automation identifiers, from uiautomationcoreapi.h and the "UI
// Automation Control Types", "Control Pattern Identifiers" and "Property
// Identifiers" pages
// (https://learn.microsoft.com/windows/win32/winauto/uiauto-entry-propids).
const (
	ctButton       = 50000
	ctCheckBox     = 50002
	ctComboBox     = 50003
	ctEdit         = 50004
	ctHyperlink    = 50005
	ctImage        = 50006
	ctListItem     = 50007
	ctList         = 50008
	ctMenu         = 50009
	ctMenuBar      = 50010
	ctMenuItem     = 50011
	ctProgressBar  = 50012
	ctRadioButton  = 50013
	ctScrollBar    = 50014
	ctSlider       = 50015
	ctSpinner      = 50016
	ctTab          = 50018
	ctTabItem      = 50019
	ctText         = 50020
	ctToolBar      = 50021
	ctToolTip      = 50022
	ctTree         = 50023
	ctTreeItem     = 50024
	ctGroup        = 50026
	ctDataItem     = 50029
	ctDocument     = 50030
	ctWindow       = 50032
	ctPane         = 50033
	ctHeaderItem   = 50035
	ctTable        = 50036
	ctSeparator    = 50038
	patInvoke      = 10000
	patValue       = 10002
	patRangeValue  = 10003
	patSelection   = 10001
	patScrollItem  = 10017
	patWindow      = 10009
	patExpand      = 10005
	patSelItem     = 10010
	patToggle      = 10015
	patGrid        = 10006
	patGridItem    = 10007
	patTable       = 10012
	patTableItem   = 10013
	patText        = 10014
	propBounds     = 30001
	propProcessID  = 30002
	propControl    = 30003
	propLocalized  = 30004
	propName       = 30005
	propHasFocus   = 30008
	propFocusable  = 30009
	propEnabled    = 30010
	propAutomation = 30011
	propHelp       = 30013
	propIsControl  = 30016
	propIsContent  = 30017
	propPassword   = 30019
	propOffscreen  = 30022
	propFramework  = 30024
	propRequired   = 30025
	propValueValue = 30045
	propValueRO    = 30046
	propRangeValue = 30047
	propRangeRO    = 30048
	propRangeMin   = 30049
	propRangeMax   = 30050
	propRangeLarge = 30051
	propRangeSmall = 30052
	propExpand     = 30070
	propSelected   = 30079
	propToggle     = 30086
	propLiveSet    = 30135
	propLandmark   = 30157
	propLocLand    = 30158
	propHeading    = 30173
	propIsDialog   = 30174
	propAccel      = 30006
	propCulture    = 30015
	propDataValid  = 30103
	propIsModal    = 30077 // Window IsModal
	propLabeledBy  = 30018
	propOrient     = 30023
	propAriaRole   = 30101
	propAriaProps  = 30102
	propController = 30104
	propDescribed  = 30105
	propFlowsTo    = 30106
	propPosInSet   = 30152
	propSizeOfSet  = 30153
	propLevel      = 30154

	evFocusChanged = 20005
	evStructure    = 20002
	evInvoked      = 20009
	evSelected     = 20012
	evSelectionBad = 20013 // Selection_Invalidated
	evTextSelected = 20014 // Text_TextSelectionChanged
	evTextChanged  = 20015
	evLiveRegion   = 20024 // LiveRegionChanged

	attrIsReadOnly = 40015 // UIA_IsReadOnlyAttributeId

	frameworkID = "OnePlatform"
)

// patterns is the set of control patterns a node supports.
type patterns uint16

const (
	patInvokeBit patterns = 1 << iota
	patToggleBit
	patValueBit
	patRangeBit
	patSelItemBit
	patExpandBit
	patTableBit // Grid and Table
	patCellBit  // GridItem and TableItem, where the cell is in a table
	patTextBit
	patScrollBit
	patSelectionBit
	patWindowBit
)

func (p patterns) has(f patterns) bool { return p&f == f }

func isToggleRole(r a11y.Role) bool {
	switch r {
	case a11y.RoleCheckBox, a11y.RoleSwitch, a11y.RoleToggleButton, a11y.RoleMenuItemCheckBox:
		return true
	}
	return false
}

func isSelectionItemRole(r a11y.Role) bool {
	switch r {
	case a11y.RoleRadioButton, a11y.RoleMenuItemRadio, a11y.RoleTab, a11y.RoleOption:
		return true
	}
	return false
}

// picked is SelectionItem's IsSelected: a radio button or radio menu item is
// selected by being checked (Core-AAM 1.2, aria-checked).
func picked(n *a11y.Node) bool {
	return a11ytree.Picked(n) || n.Role == a11y.RoleMenuItemRadio && n.States.Has(a11y.StateChecked)
}

func isTextRole(r a11y.Role) bool {
	switch r {
	case a11y.RoleTextField, a11y.RoleTextArea, a11y.RoleSearchField:
		return true
	}
	return false
}

// hasTextPattern reports whether a node's text can be read by character, word
// and line: a text field that tells it, and static text.
func hasTextPattern(n *a11y.Node) bool {
	if n.States.Has(a11y.StatePassword) {
		return false
	}
	switch n.Role {
	case a11y.RoleStaticText, a11y.RoleParagraph, a11y.RoleHeading:
		return n.Text != ""
	}
	return isTextRole(n.Role) && (n.Text != "" || n.HasAction(a11y.ActionSetSelection))
}

// patternsOf maps a node to the patterns it offers, following the UIA column
// of WAI-ARIA Core-AAM 1.2: toggles and radios are not invokable, a numeric
// node is a range, a text node has a value, and an expandable node expands. A
// table is a grid and a table, its cells are items of both, and a text field
// that tells its text (or takes a selection) has the Text pattern, unless it
// holds a password.
func patternsOf(n *a11y.Node) patterns {
	var p patterns
	switch {
	case isToggleRole(n.Role):
		p |= patToggleBit
	case isSelectionItemRole(n.Role) || n.States.Has(a11y.StateSelectable) || n.States.Has(a11y.StateSelected):
		p |= patSelItemBit
	case n.HasAction(a11y.ActionPress):
		p |= patInvokeBit
	}
	switch {
	case n.HasRange():
		p |= patRangeBit
		// Core-AAM: aria-valuetext is read through the Value pattern.
		if n.Attributes["valuetext"] != "" {
			p |= patValueBit
		}
	case isTextRole(n.Role) || n.HasAction(a11y.ActionSetValue):
		p |= patValueBit
	}
	if n.Role == a11y.RoleDialog || n.Role == a11y.RoleAlertDialog {
		p |= patWindowBit
	}
	if n.HasAction(a11y.ActionScrollIntoView) {
		p |= patScrollBit
	}
	if a11ytree.IsSelectionContainer(n.Role) && n.Role != a11y.RoleTable {
		p |= patSelectionBit
	}
	if n.States.Has(a11y.StateExpandable) || n.States.Has(a11y.StateExpanded) ||
		n.HasAction(a11y.ActionExpand) || n.HasAction(a11y.ActionCollapse) {
		p |= patExpandBit
	}
	switch {
	case n.Role == a11y.RoleTable:
		p |= patTableBit
	case a11ytree.IsCell(n.Role):
		p |= patCellBit
	case hasTextPattern(n):
		p |= patTextBit
	}
	return p
}

// controlType maps a role to a ControlType identifier (Core-AAM 1.2, UIA
// column). A column header is a DataItem there; a row header a HeaderItem.
func controlType(r a11y.Role) int32 {
	switch r {
	case a11y.RoleDocument:
		return ctDocument
	case a11y.RoleParagraph, a11y.RoleStaticText, a11y.RoleHeading:
		return ctText
	case a11y.RoleLink:
		return ctHyperlink
	case a11y.RoleImage:
		return ctImage
	case a11y.RoleButton, a11y.RoleToggleButton, a11y.RoleMenuButton, a11y.RoleSwitch:
		return ctButton
	case a11y.RoleCheckBox:
		return ctCheckBox
	case a11y.RoleRadioButton:
		return ctRadioButton
	case a11y.RoleRadioGroup, a11y.RoleListBox, a11y.RoleList:
		return ctList
	case a11y.RoleTextField, a11y.RoleTextArea, a11y.RoleSearchField:
		return ctEdit
	case a11y.RoleComboBox:
		return ctComboBox
	case a11y.RoleOption, a11y.RoleListItem:
		return ctListItem
	case a11y.RoleMenu:
		return ctMenu
	case a11y.RoleMenuBar:
		return ctMenuBar
	case a11y.RoleMenuItem, a11y.RoleMenuItemCheckBox, a11y.RoleMenuItemRadio:
		return ctMenuItem
	case a11y.RoleSlider:
		return ctSlider
	case a11y.RoleSpinButton:
		return ctSpinner
	case a11y.RoleProgressBar, a11y.RoleMeter:
		return ctProgressBar
	case a11y.RoleTab:
		return ctTabItem
	case a11y.RoleTabList:
		return ctTab
	case a11y.RoleTabPanel, a11y.RoleDialog, a11y.RoleAlertDialog:
		return ctPane
	case a11y.RoleTable:
		return ctTable
	case a11y.RoleRow, a11y.RoleCell, a11y.RoleColumnHeader:
		return ctDataItem
	case a11y.RoleRowHeader:
		return ctHeaderItem
	case a11y.RoleTree:
		return ctTree
	case a11y.RoleTreeItem:
		return ctTreeItem
	case a11y.RoleToolbar:
		return ctToolBar
	case a11y.RoleSeparator:
		return ctSeparator
	case a11y.RoleScrollBar:
		return ctScrollBar
	case a11y.RoleTooltip:
		return ctToolTip
	}
	// Generic, Group, Article, Alert, Status and the landmarks.
	return ctGroup
}

// localizedControlType is the string a screen reader speaks where the
// ControlType's own would lose the role: the ARIA role's name (Core-AAM 1.2).
// Empty means the ControlType's default.
func localizedControlType(r a11y.Role) string {
	switch r {
	case a11y.RoleArticle:
		return "article"
	case a11y.RoleHeading:
		return "heading"
	case a11y.RoleSwitch:
		return "toggleswitch"
	case a11y.RoleToggleButton:
		return "toggle button"
	case a11y.RoleDialog:
		return "dialog"
	case a11y.RoleAlertDialog:
		return "alert dialog"
	case a11y.RoleSearchField:
		return "search box"
	case a11y.RoleMeter:
		return "meter"
	case a11y.RoleRow:
		return "row"
	case a11y.RoleCell:
		return "item"
	case a11y.RoleColumnHeader:
		return "column header"
	case a11y.RoleAlert:
		return "alert"
	case a11y.RoleStatus:
		return "status"
	}
	if _, name := landmark(r); name != "" {
		return name
	}
	return ""
}

// UI Automation landmark types
// (https://learn.microsoft.com/windows/win32/winauto/uiauto-landmarktype-ids).
const (
	lmCustom     = 80000
	lmForm       = 80001
	lmMain       = 80002
	lmNavigation = 80003
	lmSearch     = 80004
)

// landmark returns a landmark role's LandmarkType and its localized name; 0
// for a role that is not a landmark.
func landmark(r a11y.Role) (int32, string) {
	switch r {
	case a11y.RoleNavigation:
		return lmNavigation, "navigation"
	case a11y.RoleMain:
		return lmMain, "main"
	case a11y.RoleSearch:
		return lmSearch, "search"
	case a11y.RoleForm:
		return lmForm, "form"
	case a11y.RoleBanner:
		return lmCustom, "banner"
	case a11y.RoleContentInfo:
		return lmCustom, "content information"
	case a11y.RoleComplementary:
		return lmCustom, "complementary"
	case a11y.RoleRegion:
		return lmCustom, "region"
	}
	return 0, ""
}

// Toggle states, from ToggleState
// (https://learn.microsoft.com/windows/win32/api/uiautomationcore/ne-uiautomationcore-togglestate).
const (
	toggleOff           = 0
	toggleOn            = 1
	toggleIndeterminate = 2
)

func toggleState(n *a11y.Node) int32 {
	switch {
	case n.States.Has(a11y.StateMixed):
		return toggleIndeterminate
	case n.States.Has(a11y.StateChecked):
		return toggleOn
	}
	return toggleOff
}

// Expand/collapse states, from ExpandCollapseState.
const (
	expandCollapsed = 0
	expandExpanded  = 1
	expandLeaf      = 3
)

func expandState(n *a11y.Node) int32 {
	switch {
	case n.States.Has(a11y.StateExpanded):
		return expandExpanded
	case n.States.Has(a11y.StateExpandable):
		return expandCollapsed
	}
	return expandLeaf
}

// valueText is what the Value pattern reads: the text of a text node, else
// the node's value string.
func valueText(n *a11y.Node) string {
	if n.States.Has(a11y.StatePassword) {
		return "" // a password is never read back (Value pattern, IsPassword)
	}
	if n.Text != "" {
		return n.Text
	}
	return n.Value
}

// rangeSteps are the range's small and large change: a hundredth and a tenth
// of the span, the steps a keyboard user gets from a slider.
func rangeSteps(n *a11y.Node) (small, large float64) {
	span := span(n).Max - span(n).Min
	if span <= 0 {
		return 0, 0
	}
	return span / 100, span / 10
}

// vkind says which VARIANT type a property value takes.
type vkind uint8

const (
	vNone vkind = iota
	vI4
	vBool
	vR8
	vStr
	vCulture  // s is a BCP 47 tag, answered as its locale identifier
	vElement  // ids[0], answered as the element
	vElements // ids, answered as an array of elements
)

// value is a property value before it becomes a VARIANT.
type value struct {
	kind vkind
	i    int32
	f    float64
	s    string
	ids  *[]a11y.NodeID // a pointer, so that values stay comparable
}

func vInt(i int32) value     { return value{kind: vI4, i: i} }
func vBoolean(b bool) value  { return value{kind: vBool, i: b2i(b)} }
func vFloat(f float64) value { return value{kind: vR8, f: f} }
func vString(s string) value { return value{kind: vStr, s: s} }
func b2i(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// nodeCtx is what a property needs besides the node.
type nodeCtx struct {
	title     string      // the window title, the root's name when it has none
	root      bool        // the node is the window's root
	focused   a11y.NodeID // the provider's focused node
	offscreen bool        // the node's rectangle is empty or outside the window
}

// isControl reports whether the node is a control element: every node is
// except a nameless generic container, which UI Automation's control view
// skips.
func isControl(n *a11y.Node, c nodeCtx) bool {
	if c.root {
		return true
	}
	return !(n.Role == a11y.RoleGeneric && name(n, c) == "")
}

// name is the element's Name: the node's, for the root without one the
// window's title, and for a live region without one what it says, which is
// what a screen reader reads on LiveRegionChanged.
func name(n *a11y.Node, c nodeCtx) string {
	if n.Name == "" && c.root {
		return c.title
	}
	if n.Name == "" && (n.Live == a11y.LivePolite || n.Live == a11y.LiveAssertive) && !n.States.Has(a11y.StatePassword) {
		return n.Text
	}
	return n.Name
}

// property answers GetPropertyValue for a node; vNone is "use the default".
func property(n *a11y.Node, c nodeCtx, id int32) value {
	pats := patternsOf(n)
	switch id {
	case propControl:
		if c.root {
			return vInt(ctWindow)
		}
		return vInt(controlType(n.Role))
	case propLocalized:
		if c.root {
			return value{}
		}
		if n.RoleDescription != "" {
			return vString(n.RoleDescription)
		}
		if s := localizedControlType(n.Role); s != "" {
			return vString(s)
		}
	case propName:
		if s := name(n, c); s != "" {
			return vString(s)
		}
	case propHasFocus:
		return vBoolean(n.States.Has(a11y.StateFocused) || c.focused == n.ID)
	case propFocusable:
		return vBoolean(n.States.Has(a11y.StateFocusable))
	case propEnabled:
		return vBoolean(!n.States.Has(a11y.StateDisabled))
	case propAutomation:
		return vString(strconv.FormatInt(int64(n.ID), 10))
	case propHelp:
		// Core-AAM: an empty field's hint is help text too.
		if s := cmp.Or(n.Description, n.Placeholder); s != "" {
			return vString(s)
		}
	case propAccel:
		if n.Shortcut != "" {
			return vString(n.Shortcut)
		}
	case propCulture:
		if n.Language != "" {
			return value{kind: vCulture, s: n.Language}
		}
	case propOrient: // OrientationType: horizontal 1, vertical 2
		switch {
		case n.States.Has(a11y.StateHorizontal):
			return vInt(1)
		case n.States.Has(a11y.StateVertical):
			return vInt(2)
		}
	case propIsModal:
		if pats.has(patWindowBit) {
			return vBoolean(n.States.Has(a11y.StateModal))
		}
	case propDataValid:
		if n.States.Has(a11y.StateInvalid) {
			return vBoolean(false)
		}
	case propAriaProps:
		if s := ariaProperties(n); s != "" {
			return vString(s)
		}
	case propPosInSet:
		if n.PosInSet > 0 {
			return vInt(int32(min(n.PosInSet, math.MaxInt32)))
		}
	case propSizeOfSet:
		if n.SetSize > 0 {
			return vInt(int32(min(n.SetSize, math.MaxInt32)))
		}
	case propLevel:
		if n.Level > 0 && n.Role != a11y.RoleHeading {
			return vInt(int32(min(n.Level, math.MaxInt32)))
		}
	case propLabeledBy:
		if t := a11ytree.Targets(n, a11y.RelationLabelledBy); len(t) > 0 {
			return value{kind: vElement, ids: &t}
		}
	case propController:
		// Core-AAM: aria-errormessage is ControllerFor too.
		t := slices.Concat(a11ytree.Targets(n, a11y.RelationControls), a11ytree.Targets(n, a11y.RelationErrorMessage))
		if len(t) > 0 {
			return value{kind: vElements, ids: &t}
		}
	case propDescribed:
		// Core-AAM: aria-details is DescribedBy too.
		t := slices.Concat(a11ytree.Targets(n, a11y.RelationDescribedBy), a11ytree.Targets(n, a11y.RelationDetails))
		if len(t) > 0 {
			return value{kind: vElements, ids: &t}
		}
	case propFlowsTo:
		if t := a11ytree.Targets(n, a11y.RelationFlowsTo); len(t) > 0 {
			return value{kind: vElements, ids: &t}
		}
	case propIsControl, propIsContent:
		return vBoolean(isControl(n, c))
	case propPassword:
		return vBoolean(n.States.Has(a11y.StatePassword))
	case propOffscreen:
		return vBoolean(c.offscreen)
	case propFramework:
		return vString(frameworkID)
	case propRequired:
		return vBoolean(n.States.Has(a11y.StateRequired))
	case propLandmark:
		// A form or region with no name is not a landmark (Core-AAM 1.2).
		if t, _ := landmark(n.Role); t != 0 && !unnamedLandmark(n) {
			return vInt(t)
		}
	case propLocLand:
		if t, s := landmark(n.Role); t == lmCustom && !unnamedLandmark(n) {
			return vString(s)
		}
	case propHeading:
		if n.Role == a11y.RoleHeading && n.Level >= 1 {
			lv := n.Level
			if lv > 9 {
				lv = 9
			}
			return vInt(80050 + int32(lv)) // HeadingLevel1 is 80051
		}
	case propLiveSet:
		if v, ok := liveSetting(n); ok {
			return vInt(v)
		}
	case propIsDialog:
		if n.Role == a11y.RoleDialog || n.Role == a11y.RoleAlertDialog {
			return vBoolean(true)
		}
	case propToggle:
		if pats.has(patToggleBit) {
			return vInt(toggleState(n))
		}
	case propExpand:
		if pats.has(patExpandBit) {
			return vInt(expandState(n))
		}
	case propSelected:
		if pats.has(patSelItemBit) {
			return vBoolean(picked(n))
		}
	case propValueValue:
		if pats.has(patValueBit) {
			return vString(valueText(n))
		}
	case propValueRO:
		if pats.has(patValueBit) {
			return vBoolean(readOnly(n))
		}
	case propRangeValue:
		if n.HasRange() {
			return vFloat(span(n).Value)
		}
	case propRangeRO:
		if n.HasRange() {
			return vBoolean(readOnly(n))
		}
	case propRangeMin:
		if n.HasRange() {
			return vFloat(span(n).Min)
		}
	case propRangeMax:
		if n.HasRange() {
			return vFloat(span(n).Max)
		}
	case propRangeSmall:
		if n.HasRange() {
			s, _ := rangeSteps(n)
			return vFloat(s)
		}
	case propRangeLarge:
		if n.HasRange() {
			_, l := rangeSteps(n)
			return vFloat(l)
		}
	}
	return value{}
}

// ariaProperties is the AriaProperties string: "name=value" pairs for what has
// no property of its own (Core-AAM 1.2).
func ariaProperties(n *a11y.Node) string {
	var out []string
	if n.Current != "" {
		// Separators cannot be part of a value.
		out = append(out, "current="+strings.NewReplacer(";", "", "=", "").Replace(n.Current))
	}
	if n.States.Has(a11y.StateHasPopup) {
		out = append(out, "haspopup=true")
	}
	if n.States.Has(a11y.StateBusy) {
		out = append(out, "busy=true")
	}
	if n.Attributes["atomic"] == "true" {
		out = append(out, "atomic=true")
	}
	return strings.Join(out, ";")
}

// liveSetting is the node's LiveSetting (Off 0, Polite 1, Assertive 2): what
// the node says, else what its role implies (Core-AAM 1.2).
func liveSetting(n *a11y.Node) (int32, bool) {
	switch {
	case n.Live == a11y.LiveOff:
		return 0, true
	case n.Live == a11y.LivePolite:
		return 1, true
	case n.Live == a11y.LiveAssertive, n.Role == a11y.RoleAlert:
		return 2, true
	case n.Role == a11y.RoleStatus:
		return 1, true
	}
	return 0, false
}

// readOnly is true for a value the application will not accept: a ReadOnly
// node, or one with no SetValue action.
func readOnly(n *a11y.Node) bool {
	return n.States.Has(a11y.StateReadOnly) || !n.HasAction(a11y.ActionSetValue)
}

// unnamedLandmark is true for a form or region without a name, which is no
// landmark.
func unnamedLandmark(n *a11y.Node) bool {
	return (n.Role == a11y.RoleForm || n.Role == a11y.RoleRegion) && n.Name == ""
}

// providerOptions is what ProviderOptions reports: ProviderOptions_ServerSideProvider
// (0x2), so the core treats the element as the application's own and delivers
// the events raised for it, plus ProviderOptions_UseComThreading (0x20)
// (https://learn.microsoft.com/windows/win32/api/uiautomationcore/ne-uiautomationcore-provideroptions).
const providerOptions = 0x22

// span is the node's range, zero for none.
func span(n *a11y.Node) a11y.Range {
	if n.Range == nil {
		return a11y.Range{}
	}
	return *n.Range
}
