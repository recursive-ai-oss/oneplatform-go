package uia

import (
	"strconv"

	"recursiveai.org/go/oneplatform/a11y"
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
	patExpand      = 10005
	patSelItem     = 10010
	patToggle      = 10015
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

	evFocusChanged = 20005
	evStructure    = 20002
	evInvoked      = 20009
	evSelected     = 20012

	frameworkID = "OnePlatform"
)

// patterns is the set of control patterns a node supports.
type patterns uint8

const (
	patInvokeBit patterns = 1 << iota
	patToggleBit
	patValueBit
	patRangeBit
	patSelItemBit
	patExpandBit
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

func isTextRole(r a11y.Role) bool {
	switch r {
	case a11y.RoleTextField, a11y.RoleTextArea, a11y.RoleSearchField:
		return true
	}
	return false
}

// patternsOf maps a node to the patterns it offers, following the UIA column
// of WAI-ARIA Core-AAM 1.2: toggles and radios are not invokable, a numeric
// node is a range, a text node has a value, and an expandable node expands.
// Table, grid and text patterns are not offered.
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
	case isTextRole(n.Role) || n.HasAction(a11y.ActionSetValue):
		p |= patValueBit
	}
	if n.States.Has(a11y.StateExpandable) || n.States.Has(a11y.StateExpanded) ||
		n.HasAction(a11y.ActionExpand) || n.HasAction(a11y.ActionCollapse) {
		p |= patExpandBit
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
	span := n.Maximum - n.Minimum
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
)

// value is a property value before it becomes a VARIANT.
type value struct {
	kind vkind
	i    int32
	f    float64
	s    string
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
	return !(n.Role == a11y.RoleGeneric && n.Name == "")
}

// name is the element's Name: the node's, or for the root without one the
// window's title.
func name(n *a11y.Node, c nodeCtx) string {
	if n.Name == "" && c.root {
		return c.title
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
		if n.Description != "" {
			return vString(n.Description)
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
		switch n.Role {
		case a11y.RoleAlert:
			return vInt(2) // Assertive
		case a11y.RoleStatus:
			return vInt(1) // Polite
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
			return vBoolean(n.States.Has(a11y.StateSelected))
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
			return vFloat(*n.Number)
		}
	case propRangeRO:
		if n.HasRange() {
			return vBoolean(readOnly(n))
		}
	case propRangeMin:
		if n.HasRange() {
			return vFloat(n.Minimum)
		}
	case propRangeMax:
		if n.HasRange() {
			return vFloat(n.Maximum)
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
