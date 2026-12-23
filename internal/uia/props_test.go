package uia

import (
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

func TestPropertiesOfWhatThePageSays(t *testing.T) {
	n := a11y.Node{ID: 5, Role: a11y.RoleTreeItem, Level: 2, PosInSet: 3, SetSize: 9, Shortcut: "Alt+S",
		RoleDescription: "leaf", Placeholder: "hint", Current: "page",
		States:  a11y.StateHasPopup | a11y.StateVertical,
		Actions: []a11y.Action{a11y.ActionScrollIntoView},
		Relations: []a11y.Relation{{Kind: a11y.RelationControls, Targets: []a11y.NodeID{7}},
			{Kind: a11y.RelationErrorMessage, Targets: []a11y.NodeID{8}}}}
	for id, want := range map[int32]value{
		propLevel: vInt(2), propPosInSet: vInt(3), propSizeOfSet: vInt(9), propOrient: vInt(2),
		propAccel: vString("Alt+S"), propLocalized: vString("leaf"), propHelp: vString("hint"),
		propAriaProps: vString("current=page;haspopup=true"),
	} {
		if got := property(&n, nodeCtx{}, id); got != want {
			t.Errorf("property %d = %+v, want %+v", id, got, want)
		}
	}
	if got := property(&n, nodeCtx{}, propController); got.kind != vElements || len(*got.ids) != 2 {
		t.Errorf("controller for = %+v", got)
	}
	bad := a11y.Node{Role: a11y.RoleSlider, States: a11y.StateInvalid, Range: &a11y.Range{}, Value: "two", Attributes: map[string]string{"valuetext": "two", "atomic": "true"}}
	if p := patternsOf(&bad); !p.has(patValueBit|patRangeBit) || property(&bad, nodeCtx{}, propDataValid) != vBoolean(false) || property(&bad, nodeCtx{}, propAriaProps) != vString("atomic=true") {
		t.Errorf("value text, validity or atomic are missing: %v", p)
	}
	if p := patternsOf(&n); !p.has(patScrollBit) {
		t.Error("no scroll item pattern")
	}
	if p := patternsOf(&a11y.Node{Role: a11y.RoleListBox}); !p.has(patSelectionBit) {
		t.Error("no selection pattern")
	}
}

func TestModalDialogHasTheWindowPattern(t *testing.T) {
	n := a11y.Node{Role: a11y.RoleDialog, States: a11y.StateModal}
	if p := patternsOf(&n); !p.has(patWindowBit) || property(&n, nodeCtx{}, propIsModal) != vBoolean(true) {
		t.Errorf("patterns %v", p)
	}
}

func TestStaticTextHasTheTextPatternAndLaidOutLines(t *testing.T) {
	if p := patternsOf(&a11y.Node{Role: a11y.RoleStaticText, Text: "a"}); !p.has(patTextBit) || p.has(patValueBit) {
		t.Errorf("static text patterns %v", p)
	}
	text := []rune("ab cd")
	if got := expand(text, textSpan{4, 4}, unitLine, 3); got != (textSpan{3, 5}) {
		t.Errorf("line %v", got)
	}
	if got := expand(text, textSpan{4, 4}, unitParagraph, 3); got != (textSpan{0, 5}) {
		t.Errorf("paragraph %v", got)
	}
}
