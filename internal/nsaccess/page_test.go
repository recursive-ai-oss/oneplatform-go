package nsaccess

import (
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

func TestWhatThePageSays(t *testing.T) {
	n := a11y.Node{Role: a11y.RoleSlider, Placeholder: "hint", States: a11y.StateVertical,
		Bounds:    a11y.Rect{Width: 100, Height: 10},
		Relations: []a11y.Relation{{Kind: a11y.RelationLabelledBy, Targets: []a11y.NodeID{2}}, {Kind: a11y.RelationFlowsTo, Targets: []a11y.NodeID{3}}}}
	for _, sel := range []string{"accessibilityPlaceholderValue", "accessibilityTitleUIElement", "accessibilityLinkedUIElements", "accessibilityOrientation"} {
		if !Allows(&n, sel) || Allows(&a11y.Node{Role: a11y.RoleButton}, sel) {
			t.Errorf("%s offered wrongly", sel)
		}
	}
	if l := Linked(&n); len(l) != 1 || l[0] != 3 || Orientation(&n) != 1 {
		t.Errorf("linked %v, orientation %d", l, Orientation(&n))
	}
	p := a11y.Node{Role: a11y.RoleParagraph, Name: "a", Text: "a"}
	if v := ValueOf(&p); v.Str != "a" || Label(&p) != "" || RoleOf(&p).Role != "AXStaticText" {
		t.Errorf("a paragraph reads %q, %+v, %v", Label(&p), v, RoleOf(&p))
	}
}

func TestExtraAttributes(t *testing.T) {
	n := a11y.Node{Live: a11y.LivePolite, Current: "page", Shortcut: "Alt+S", Language: "fr", PosInSet: 2, SetSize: 3,
		States: a11y.StateHasPopup, Attributes: map[string]string{"atomic": "true"},
		Relations: []a11y.Relation{{Kind: a11y.RelationErrorMessage, Targets: []a11y.NodeID{7}}}}
	var got []string
	for _, x := range Extras(&n) {
		got = append(got, fmt.Sprint(x.Name, "=", x.Value.Str, x.Value.Num, x.Elements))
	}
	want := "AXARIALive=polite0 [] AXARIAAtomic=1 [] AXARIACurrent=page0 [] AXHasPopup=1 [] AXKeyShortcutsValue=Alt+S0 [] AXLanguage=fr0 [] AXARIAPosInSet=2 [] AXARIASetSize=3 [] AXErrorMessageElements=0 [7]"
	if s := strings.Join(got, " "); s != want {
		t.Errorf("got %s", s)
	}
	if Extras(&a11y.Node{}) != nil {
		t.Error("a bare node has extras")
	}
}

func TestStaticTextIsReadByLine(t *testing.T) {
	if !Allows(&a11y.Node{Role: a11y.RoleStaticText, Text: "a"}, "accessibilityRangeForLine:") {
		t.Error("static text is not readable")
	}
	if l := LineForIndex("ab cd", 4, 3); l != 1 {
		t.Errorf("line %d", l)
	}
	if at, n := RangeForLine("ab cd", 1, 3); at != 3 || n != 2 {
		t.Errorf("range %d %d", at, n)
	}
}
