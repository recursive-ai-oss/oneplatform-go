package atspi

import "testing"

// The numbers below were read from the Atspi-2.0 typelib of at-spi2-core
// 2.60.0 (Atspi.Role and Atspi.StateType), the public enumeration screen
// readers use; ATSPI_ROLE_PUSH_BUTTON appears there as Role.BUTTON.
func TestRoleNumbers(t *testing.T) {
	for _, r := range []struct {
		name      string
		got, want uint32
	}{
		{"Alert", roleAlert, 2},
		{"CheckBox", roleCheckBox, 7},
		{"CheckMenu", roleCheckMenu, 8},
		{"ColumnHeader", roleColumnHeader, 10},
		{"ComboBox", roleComboBox, 11},
		{"Dialog", roleDialog, 16},
		{"Frame", roleFrame, 23},
		{"Image", roleImage, 27},
		{"Link", roleLink, 88},
		{"List", roleList, 31},
		{"ListItem", roleListItem, 32},
		{"Menu", roleMenu, 33},
		{"MenuBar", roleMenuBar, 34},
		{"MenuItem", roleMenuItem, 35},
		{"PageTab", rolePageTab, 37},
		{"PageTabList", rolePageTabList, 38},
		{"Panel", rolePanel, 39},
		{"PasswordText", rolePasswordText, 40},
		{"ProgressBar", roleProgressBar, 42},
		{"PushButton", rolePushButton, 43},
		{"RadioButton", roleRadioButton, 44},
		{"RadioMenu", roleRadioMenu, 45},
		{"RowHeader", roleRowHeader, 47},
		{"ScrollBar", roleScrollBar, 48},
		{"ScrollPane", roleScrollPane, 49},
		{"Separator", roleSeparator, 50},
		{"Slider", roleSlider, 51},
		{"SpinButton", roleSpinButton, 52},
		{"StatusBar", roleStatusBar, 54},
		{"Table", roleTable, 55},
		{"TableCell", roleTableCell, 56},
		{"ToggleButton", roleToggleButton, 62},
		{"ToolBar", roleToolBar, 63},
		{"ToolTip", roleToolTip, 64},
		{"Tree", roleTree, 65},
		{"Paragraph", roleParagraph, 73},
		{"Application", roleApplication, 75},
		{"Entry", roleEntry, 79},
		{"DocFrame", roleDocFrame, 82},
		{"Heading", roleHeading, 83},
		{"Section", roleSection, 85},
		{"Form", roleForm, 87},
		{"TableRow", roleTableRow, 90},
		{"TreeItem", roleTreeItem, 91},
		{"DocumentWeb", roleDocumentWeb, 95},
		{"ListBox", roleListBox, 98},
		{"Notification", roleNotification, 101},
		{"LevelBar", roleLevelBar, 103},
		{"Article", roleArticle, 109},
		{"Landmark", roleLandmark, 110},
		{"Static", roleStatic, 116},
	} {
		if r.got != r.want {
			t.Errorf("role%s = %d, want %d", r.name, r.got, r.want)
		}
	}
}

func TestStateNumbers(t *testing.T) {
	for _, s := range []struct {
		name      string
		got, want int
	}{
		{"stBusy", stBusy, 3},
		{"stChecked", stChecked, 4},
		{"stCollapsed", stCollapsed, 5},
		{"stDefunct", stDefunct, 6},
		{"stEditable", stEditable, 7},
		{"stEnabled", stEnabled, 8},
		{"stExpandable", stExpandable, 9},
		{"stExpanded", stExpanded, 10},
		{"stFocusable", stFocusable, 11},
		{"stFocused", stFocused, 12},
		{"stModal", stModal, 16},
		{"stMultiLine", stMultiLine, 17},
		{"stOpaque", stOpaque, 19},
		{"stResizable", stResizable, 21},
		{"stSelectable", stSelectable, 22},
		{"stSelected", stSelected, 23},
		{"stSensitive", stSensitive, 24},
		{"stShowing", stShowing, 25},
		{"stSingleLine", stSingleLine, 26},
		{"stVisible", stVisible, 30},
		{"stIndeterminate", stIndeterminate, 32},
		{"stRequired", stRequired, 33},
		{"stInvalidEntry", stInvalidEntry, 36},
		{"stCheckable", stCheckable, 41},
		{"stHasPopup", stHasPopup, 42},
		{"stReadOnly", stReadOnly, 43},
		{"stActive", stActive, 1},
	} {
		if s.got != s.want {
			t.Errorf("%s = %d, want %d", s.name, s.got, s.want)
		}
	}
	if stateNames[stFocused] != "focused" || stateNames[stReadOnly] != "read-only" || stateNames[stIndeterminate] != "indeterminate" {
		t.Error("stateNames out of step with the StateType numbers")
	}
}
