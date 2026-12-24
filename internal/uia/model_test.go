package uia

import (
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

// TestControlTypes holds every role to the ControlType of WAI-ARIA Core-AAM
// 1.2's UI Automation column.
func TestControlTypes(t *testing.T) {
	want := map[string]int32{
		"Generic": ctGroup, "Group": ctGroup, "Document": ctDocument, "Article": ctGroup, "Paragraph": ctText,
		"StaticText": ctText, "Heading": ctText, "Link": ctHyperlink, "Image": ctImage, "Button": ctButton,
		"ToggleButton": ctButton, "MenuButton": ctButton, "CheckBox": ctCheckBox, "Switch": ctButton,
		"RadioButton": ctRadioButton, "RadioGroup": ctList, "TextField": ctEdit, "TextArea": ctEdit,
		"SearchField": ctEdit, "ComboBox": ctComboBox, "ListBox": ctList, "Option": ctListItem, "List": ctList,
		"ListItem": ctListItem, "Menu": ctMenu, "MenuBar": ctMenuBar, "MenuItem": ctMenuItem,
		"MenuItemCheckBox": ctMenuItem, "MenuItemRadio": ctMenuItem, "Slider": ctSlider, "SpinButton": ctSpinner,
		"ProgressBar": ctProgressBar, "Meter": ctProgressBar, "Tab": ctTabItem, "TabList": ctTab, "TabPanel": ctPane,
		"Table": ctTable, "Row": ctDataItem, "Cell": ctDataItem, "ColumnHeader": ctDataItem, "RowHeader": ctHeaderItem,
		"Tree": ctTree, "TreeItem": ctTreeItem, "Toolbar": ctToolBar, "Separator": ctSeparator, "ScrollBar": ctScrollBar,
		"Tooltip": ctToolTip, "Dialog": ctPane, "AlertDialog": ctPane, "Alert": ctGroup, "Status": ctGroup,
		"Navigation": ctGroup, "Main": ctGroup, "Banner": ctGroup, "ContentInfo": ctGroup, "Complementary": ctGroup,
		"Region": ctGroup, "Search": ctGroup, "Form": ctGroup,
	}
	for name, ct := range want {
		r, ok := a11y.ParseRole(name)
		if !ok {
			t.Fatalf("unknown role %s", name)
		}
		if got := controlType(r); got != ct {
			t.Errorf("%s: ControlType %d, want %d", name, got, ct)
		}
		delete(want, name)
	}
	// Every role is covered by the table.
	for r := a11y.Role(0); r.String() != "" && !isUnknown(r); r++ {
		if controlType(r) == 0 {
			t.Errorf("%v has no ControlType", r)
		}
	}
}

func isUnknown(r a11y.Role) bool { _, ok := a11y.ParseRole(r.String()); return !ok }

func TestLandmarks(t *testing.T) {
	for _, c := range []struct {
		role a11y.Role
		id   int32
		name string
	}{
		{a11y.RoleNavigation, lmNavigation, "navigation"}, {a11y.RoleMain, lmMain, "main"},
		{a11y.RoleSearch, lmSearch, "search"}, {a11y.RoleForm, lmForm, "form"},
		{a11y.RoleBanner, lmCustom, "banner"}, {a11y.RoleRegion, lmCustom, "region"},
	} {
		if id, n := landmark(c.role); id != c.id || n != c.name {
			t.Errorf("%v: %d %q", c.role, id, n)
		}
	}
	if id, _ := landmark(a11y.RoleButton); id != 0 {
		t.Error("a button is not a landmark")
	}
}

func TestPatterns(t *testing.T) {
	press := []a11y.Action{a11y.ActionPress}
	cases := []struct {
		name string
		n    a11y.Node
		want patterns
	}{
		{"button", a11y.Node{Role: a11y.RoleButton, Actions: press}, patInvokeBit},
		{"checkbox", a11y.Node{Role: a11y.RoleCheckBox, Actions: press}, patToggleBit},
		{"switch", a11y.Node{Role: a11y.RoleSwitch, Actions: press}, patToggleBit},
		{"tab", a11y.Node{Role: a11y.RoleTab, Actions: press}, patSelItemBit},
		{"selectable", a11y.Node{Role: a11y.RoleListItem, States: a11y.StateSelectable}, patSelItemBit},
		{"text", a11y.Node{Role: a11y.RoleTextArea, Text: "x"}, patValueBit | patTextBit},
		{"slider", a11y.Node{Role: a11y.RoleSlider, Range: &a11y.Range{Value: 1}, Actions: []a11y.Action{a11y.ActionSetValue}}, patRangeBit},
		{"tree item", a11y.Node{Role: a11y.RoleTreeItem, States: a11y.StateExpandable}, patExpandBit},
		{"table", a11y.Node{Role: a11y.RoleTable}, patTableBit},
	}
	for _, c := range cases {
		if got := patternsOf(&c.n); got != c.want {
			t.Errorf("%s: patterns %b, want %b", c.name, got, c.want)
		}
	}
}

func TestProperties(t *testing.T) {
	n := a11y.Node{ID: 7, Role: a11y.RoleGeneric}
	if v := property(&n, nodeCtx{}, propIsControl); v.i != 0 {
		t.Error("a nameless generic node is not a control element")
	}
	n.Name = "named"
	if v := property(&n, nodeCtx{}, propIsControl); v.i != 1 {
		t.Error("a named generic node is a control element")
	}
	root := a11y.Node{ID: 1, Role: a11y.RoleGroup}
	if v := property(&root, nodeCtx{root: true, title: "T"}, propName); v.s != "T" {
		t.Errorf("an unnamed root takes the window title, got %q", v.s)
	}
	if v := property(&root, nodeCtx{root: true}, propControl); v.i != ctWindow {
		t.Errorf("the root is a Window, got %d", v.i)
	}
	h := a11y.Node{Role: a11y.RoleHeading, Level: 2}
	if v := property(&h, nodeCtx{}, propHeading); v.i != 80052 {
		t.Errorf("heading level 2 is 80052, got %d", v.i)
	}
	if v := property(&n, nodeCtx{}, propAutomation); v.s != "7" {
		t.Errorf("AutomationId %q", v.s)
	}
}

// A checked radio carries StateChecked, and UI Automation asks SelectionItem.
func TestCheckedRadioIsSelected(t *testing.T) {
	for _, r := range []a11y.Role{a11y.RoleRadioButton, a11y.RoleMenuItemRadio} {
		n := a11y.Node{Role: r, States: a11y.StateChecked}
		if v := property(&n, nodeCtx{}, propSelected); v.kind != vBool || v.i != 1 {
			t.Errorf("%v checked: IsSelected = %+v", r, v)
		}
		n.States = 0
		if v := property(&n, nodeCtx{}, propSelected); v.kind != vBool || v.i != 0 {
			t.Errorf("%v unchecked: IsSelected = %+v", r, v)
		}
	}
	box := a11y.Node{Role: a11y.RoleCheckBox, States: a11y.StateChecked}
	if picked(&box) {
		t.Error("a ticked check box is not selected")
	}
}
