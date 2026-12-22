package nsaccess

import (
	"math"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

func TestEveryRoleIsMapped(t *testing.T) {
	for _, r := range a11y.Roles() {
		if _, ok := roles[r]; !ok {
			t.Errorf("%v has no AX role", r)
		}
	}
}

func TestValueAndRole(t *testing.T) {
	for _, c := range []struct {
		n    a11y.Node
		role Role
		v    Value
	}{
		{a11y.Node{Role: a11y.RoleCheckBox, States: a11y.StateMixed}, Role{"AXCheckBox", ""}, Value{Kind: Integer, Num: 2}},
		{a11y.Node{Role: a11y.RoleSwitch, States: a11y.StateChecked}, Role{"AXCheckBox", "AXSwitch"}, Value{Kind: Integer, Num: 1}},
		{a11y.Node{Role: a11y.RoleTextField, States: a11y.StatePassword, Text: "héllo"}, Role{"AXTextField", "AXSecureTextField"}, Value{Kind: String, Str: "•••••"}},
		{a11y.Node{Role: a11y.RoleTextField, States: a11y.StateMultiline, Text: "a"}, Role{"AXTextArea", ""}, Value{Kind: String, Str: "a"}},
		{a11y.Node{Role: a11y.RoleSlider, Number: a11y.Float(5)}, Role{"AXSlider", ""}, Value{Kind: Number, Num: 5}},
		{a11y.Node{Role: a11y.RoleSlider, Number: a11y.Float(math.NaN())}, Role{"AXSlider", ""}, Value{}},
		{a11y.Node{Role: a11y.RoleStaticText, Name: "hi"}, Role{"AXStaticText", ""}, Value{Kind: String, Str: "hi"}},
		{a11y.Node{Role: a11y.RoleHeading, Level: 3}, Role{"AXHeading", ""}, Value{Kind: Integer, Num: 3}},
	} {
		if got := RoleOf(&c.n); got != c.role {
			t.Errorf("%v: role %v, want %v", c.n.Role, got, c.role)
		}
		if got := ValueOf(&c.n); got != c.v {
			t.Errorf("%v: value %v, want %v", c.n.Role, got, c.v)
		}
	}
}

func TestAllows(t *testing.T) {
	n := &a11y.Node{Role: a11y.RoleButton, Actions: []a11y.Action{a11y.ActionPress}}
	for sel, want := range map[string]bool{
		"accessibilityPerformPress": true, "accessibilityPerformIncrement": false, "setAccessibilityValue:": false,
		"accessibilityRows": false, "accessibilitySelectedTextRange": false, "accessibilityLabel": true,
	} {
		if got := Allows(n, sel); got != want {
			t.Errorf("%s: %v", sel, got)
		}
	}
}

func TestTextOffsets(t *testing.T) {
	const s = "a😀b\ncd\n" // the emoji is two UTF-16 units
	if Units(s) != 8 || Chars(s, 3) != 2 || Chars(s, 2) != 2 || UnitOffset(s, 2) != 3 || UnitOffset(s, 99) != 8 {
		t.Error("offsets", Units(s), Chars(s, 3), Chars(s, 2), UnitOffset(s, 2))
	}
	if a, b := Selection(s, 1, math.MaxUint); a != 1 || b != 7 {
		t.Error("selection", a, b)
	}
	if got := Substring(s, math.MaxUint, 3); got != "" {
		t.Errorf("out of range %q", got)
	}
	if got := Substring(s, 1, 3); got != "😀b" {
		t.Errorf("substring %q", got)
	}
	if l, n := SelectionRange(s, 3, 1); l != 1 || n != 3 {
		t.Error("range", l, n)
	}
	if LineForIndex(s, 4) != 0 || LineForIndex(s, 5) != 1 || LineForIndex(s, math.MaxUint) != 2 {
		t.Error("lines")
	}
	for _, c := range []struct{ line, loc, n int }{{0, 0, 5}, {1, 5, 3}, {2, 8, 0}, {3, 8, 0}, {-1, 8, 0}, {math.MaxInt, 8, 0}} {
		if l, n := RangeForLine(s, c.line); l != c.loc || n != c.n {
			t.Errorf("line %d: %d %d", c.line, l, n)
		}
	}
	if l, n := RangeForLine("", 0); l != 0 || n != 0 {
		t.Error("empty", l, n)
	}
	if l, n := RangeForIndex(s, 2); l != 1 || n != 2 {
		t.Error("character", l, n)
	}
}

func TestQueue(t *testing.T) {
	var q []a11y.Notification
	for _, n := range []a11y.Notification{
		{Kind: a11y.NotifyFocus, Node: 2}, {Kind: a11y.NotifyName, Node: 3}, {Kind: a11y.NotifyName, Node: 3},
		{Kind: a11y.NotifyAnnounce, Text: "x"}, {Kind: a11y.NotifyAnnounce, Text: "x"}, {Kind: a11y.NotifyFocus, Node: 4},
		{Kind: a11y.NotifyStructure, Node: 1}, {Kind: a11y.NotifyValue, Node: 9},
	} {
		q = Add(q, n)
	}
	q = Merge(q, func(id a11y.NodeID) a11y.NodeID {
		if id == 3 {
			return 1
		}
		return 0
	})
	var got []string
	for _, n := range q {
		got = append(got, n.Kind.String())
	}
	if want := []string{"announce", "announce", "focus", "structure", "value"}; !slices.Equal(got, want) {
		t.Error(got)
	}
	// A cycle of parents ends.
	Merge([]a11y.Notification{{Kind: a11y.NotifyStructure, Node: 5}, {Kind: a11y.NotifyName, Node: 1}},
		func(id a11y.NodeID) a11y.NodeID { return 3 - id })
	for i := range MaxPending + 10 {
		q = Add(q, a11y.Notification{Kind: a11y.NotifyName, Node: a11y.NodeID(i + 100)})
	}
	if len(q) != MaxPending {
		t.Error("length", len(q))
	}
}

func FuzzText(f *testing.F) {
	f.Add("a😀\n", uint(1), uint(9), 1)
	f.Fuzz(func(t *testing.T, s string, loc, n uint, line int) {
		Substring(s, loc, n)
		LineForIndex(s, loc)
		if l, m := RangeForIndex(s, loc); l < 0 || m < 0 || l+m > Units(s) {
			t.Errorf("character range %d %d of %d", l, m, Units(s))
		}
		if l, m := RangeForLine(s, line%64); l < 0 || m < 0 || l+m > Units(s) {
			t.Errorf("line range %d %d of %d", l, m, Units(s))
		}
	})
}
