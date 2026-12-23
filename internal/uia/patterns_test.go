package uia

import (
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

type nodes map[a11y.NodeID]a11y.Node

func (n nodes) Root() a11y.NodeID                                      { return 1 }
func (n nodes) Node(id a11y.NodeID) (a11y.Node, bool)                  { v, ok := n[id]; return v, ok }
func (n nodes) Focused() a11y.NodeID                                   { return 0 }
func (n nodes) HitTest(x, y float64) a11y.NodeID                       { return 0 }
func (n nodes) Perform(a11y.NodeID, a11y.Action, a11y.ActionArgs) bool { return false }

func TestPatternsOfTablesAndTextFields(t *testing.T) {
	for _, c := range []struct {
		n    a11y.Node
		want patterns
	}{
		{a11y.Node{Role: a11y.RoleTable}, patTableBit},
		{a11y.Node{Role: a11y.RoleCell}, patCellBit},
		{a11y.Node{Role: a11y.RoleTextArea, Text: "x"}, patValueBit | patTextBit},
		{a11y.Node{Role: a11y.RoleTextField, Actions: []a11y.Action{a11y.ActionSetSelection}}, patValueBit | patTextBit},
		{a11y.Node{Role: a11y.RoleTextField}, patValueBit},
		{a11y.Node{Role: a11y.RoleTextField, Text: "x", States: a11y.StatePassword}, patValueBit},
	} {
		if got := patternsOf(&c.n); got != c.want {
			t.Errorf("%v %q: patterns %b, want %b", c.n.Role, c.n.Text, got, c.want)
		}
	}
}

func TestLiveSetting(t *testing.T) {
	for _, c := range []struct {
		role a11y.Role
		live a11y.Live
		want int32
	}{
		{a11y.RoleGroup, a11y.LivePolite, 1},
		{a11y.RoleGroup, a11y.LiveAssertive, 2},
		{a11y.RoleStatus, a11y.LiveDefault, 1},
		{a11y.RoleAlert, a11y.LiveDefault, 2},
		{a11y.RoleAlert, a11y.LiveOff, 0},
	} {
		if got := property(&a11y.Node{Role: c.role, Live: c.live}, nodeCtx{}, propLiveSet); got != vInt(c.want) {
			t.Errorf("%v %v: %+v, want %d", c.role, c.live, got, c.want)
		}
	}
}

// A table of a header row and two rows, the second in a row group, the last
// cell spanning both columns.
func TestTableLayout(t *testing.T) {
	tree := nodes{
		1:  {Role: a11y.RoleTable, Children: []a11y.NodeID{2, 3}},
		2:  {Parent: 1, Role: a11y.RoleRow, Children: []a11y.NodeID{10, 11}},
		3:  {Parent: 1, Role: a11y.RoleGroup, Children: []a11y.NodeID{4, 5}},
		4:  {Parent: 3, Role: a11y.RoleRow, Children: []a11y.NodeID{12, 13}},
		5:  {Parent: 3, Role: a11y.RoleRow, Children: []a11y.NodeID{14}},
		10: {Parent: 2, Role: a11y.RoleColumnHeader},
		11: {Parent: 2, Role: a11y.RoleColumnHeader},
		12: {Parent: 4, Role: a11y.RoleRowHeader},
		13: {Parent: 4, Role: a11y.RoleCell},
		14: {Parent: 5, Role: a11y.RoleCell, Table: &a11y.Table{RowCount: -1, ColumnCount: -1, RowIndex: -1, ColumnIndex: -1, RowSpan: -1, ColumnSpan: 0}},
	}
	tree[14].Table.ColumnSpan = 2
	l := a11ytree.Of(tree, 1)
	if l.Rows != 3 || l.Cols != 2 {
		t.Fatalf("size %dx%d, want 3x2", l.Rows, l.Cols)
	}
	if a, b := l.CellAt(1, 1), l.CellAt(2, 1); a != 13 || b != 14 {
		t.Errorf("cells %d, %d, want 13, 14", a, b)
	}
	c, ok := l.Cell(13)
	if !ok || c.Row != 1 || c.Col != 1 {
		t.Errorf("cell 13 at %d,%d", c.Row, c.Col)
	}
	if got := l.HeadersOf(c, a11y.RoleColumnHeader); !slices.Equal(got, []a11y.NodeID{11}) {
		t.Errorf("column headers %v", got)
	}
	if got := l.HeadersOf(c, a11y.RoleRowHeader); !slices.Equal(got, []a11y.NodeID{12}) {
		t.Errorf("row headers %v", got)
	}
	if id, ok := a11ytree.TableOf(tree, 13); !ok || id != 1 {
		t.Errorf("table of 13: %d %v", id, ok)
	}
}

// Rows the application keeps out of the tree are counted and numbered as it says.
func TestTableLayoutOfAWindowOfRows(t *testing.T) {
	tree := nodes{
		1: {Role: a11y.RoleTable, Table: &a11y.Table{RowCount: 1000, ColumnCount: -1}, Children: []a11y.NodeID{2}},
		2: {Parent: 1, Role: a11y.RoleRow, Table: &a11y.Table{RowIndex: 500}, Children: []a11y.NodeID{3}},
		3: {Parent: 2, Role: a11y.RoleCell},
	}
	l := a11ytree.Of(tree, 1)
	if l.Rows != 1000 || l.Cols != 1 || l.CellAt(500, 0) != 3 || l.CellAt(0, 0) != 0 {
		t.Errorf("size %dx%d, cell %d", l.Rows, l.Cols, l.CellAt(500, 0))
	}
}

func TestTextRanges(t *testing.T) {
	text := []rune("one two, \U0001F600\nthree")
	said := func(s textSpan) string { return string(text[s.start:s.end]) }
	for unit, want := range map[int]string{unitCharacter: "w", unitWord: "two", unitLine: "one two, \U0001F600\n", unitDocument: string(text)} {
		if got := said(expand(text, textSpan{5, 5}, unit)); got != want {
			t.Errorf("unit %d: %q, want %q", unit, got, want)
		}
	}
	if s, n := moveRange(text, textSpan{0, 4}, unitWord, 1); n != 1 || said(s) != "two" {
		t.Errorf("move word: %q %d", said(s), n)
	}
	if s, n := moveRange(text, textSpan{0, 4}, unitLine, 9); n != 1 || said(s) != "three" {
		t.Errorf("move line: %q %d", said(s), n)
	}
	if s, n := moveRange(text, textSpan{3, 3}, unitCharacter, -9); n != -3 || s != (textSpan{}) {
		t.Errorf("move caret: %v %d", s, n)
	}
	if s, n := moveEndpoint(text, textSpan{0, 3}, endpointStart, unitWord, 2); n != 2 || s.start != s.end {
		t.Errorf("crossing endpoints: %v %d", s, n)
	}
	if s, ok := findText(text, textSpan{0, len(text)}, "THREE", false, true); !ok || said(s) != "three" {
		t.Errorf("find: %v %v", s, ok)
	}
	if _, ok := findText(text, textSpan{0, 3}, "two", true, false); ok {
		t.Error("found outside the range")
	}
	if got := clipUTF16(text[9:], 1); got != "" {
		t.Errorf("a surrogate pair was split: %q", got)
	}
	if got := (textSpan{4, 40}).within(text[:2]); got != (textSpan{2, 2}) {
		t.Errorf("range past shorter text: %v", got)
	}
}

func TestUnnamedLiveRegionIsNamedByItsText(t *testing.T) {
	n := a11y.Node{Role: a11y.RoleGeneric, Live: a11y.LivePolite, Text: "saved"}
	if got := property(&n, nodeCtx{}, propName); got != vString("saved") {
		t.Errorf("name %+v", got)
	}
	if !isControl(&n, nodeCtx{}) {
		t.Error("a live region has to be in the control view")
	}
}
