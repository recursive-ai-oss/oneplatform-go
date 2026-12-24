package a11y

import "slices"

// NodeID identifies a node within one provider's tree. It is chosen by the
// application, is stable while the node exists and is never 0: 0 means "no
// node" wherever an ID is optional.
type NodeID int64

// Rect is a rectangle in window coordinates, in logical pixels, origin at the
// window content's top-left.
type Rect struct {
	// X and Y are the top left corner, Width and Height the size.
	X, Y, Width, Height float64
}

// Contains reports whether the point is inside r. The right and bottom edges
// are outside.
func (r Rect) Contains(x, y float64) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.Width && y < r.Y+r.Height
}

// Node is one element of the accessibility tree. The zero value is an empty
// generic node. Empty strings mean "not set".
type Node struct {
	// ID identifies the node.
	ID NodeID
	// Parent is the node's parent, or 0 for the root.
	Parent NodeID
	// Role is what the node is.
	Role Role
	// Name is the node's accessible name: the short label read first.
	Name string
	// Description is longer help text.
	Description string
	// RoleDescription is the author's name for the kind of element, read in
	// place of the role's (ARIA aria-roledescription). Empty means the role's
	// own name.
	RoleDescription string
	// Shortcut is the key combination that activates or focuses the node, as
	// aria-keyshortcuts spells it ("Alt+Shift+P"). Empty means none is known.
	Shortcut string
	// Language is the BCP 47 tag of the language of the node's name and text,
	// as HTML's lang. Empty means unknown.
	Language string
	// Current says that the node is the current item of a set, as aria-current
	// does: "page", "step", "location", "date", "time" or "true". Empty means
	// it is not the current one.
	Current string
	// Value is the node's value as text: "5 of 10", a text field's content summary.
	Value string
	// Text is the full text of a text node, which a reader walks by character, word and line.
	Text string
	// Level is a heading's or tree item's depth, from 1; 0 is unset.
	Level int
	// PosInSet is the node's place among the items of its set, from 1, and
	// SetSize the number of items, whether or not all are in the tree
	// (aria-posinset, aria-setsize). 0 means unset; a SetSize of -1 means the
	// size is not known.
	PosInSet, SetSize int
	// Placeholder is the hint an empty field shows; it is not the name.
	Placeholder string
	// Live says how changes of the node's content are announced.
	Live Live
	// Table is the node's size or place in a table or grid; nil when it has
	// none.
	Table *Table
	// States are the node's state flags.
	States States
	// Actions are the actions the node accepts.
	Actions []Action
	// Relations are the node's ties to other nodes of the tree. Nil means none
	// are known.
	Relations []Relation
	// Bounds is the node's rectangle in window coordinates.
	Bounds Rect
	// Range is the node's numeric value and its bounds; nil when the node has
	// none.
	Range *Range
	// SelectionStart and SelectionEnd delimit the selected text in Text, as
	// character offsets; equal offsets are the caret, and 0 and 0 a caret at
	// the start or no selection.
	SelectionStart, SelectionEnd int
	// Lines say where the lines of Text are laid out, in order, for reading by
	// line and for the rectangles of characters. Nil means not known: lines
	// then end at line feeds, and a character has the node's Bounds.
	Lines []TextLine
	// Children lists the child nodes in reading order.
	Children []NodeID
	// Attributes are object attributes assistive technology reads beside the
	// role and states, such as those of a live region (ARIA in AT-SPI
	// mapping: "live", "container-live"). Linux reads all of them; UI Automation
	// reads "atomic", "valuetext" and "multiselectable", which is "true" on a
	// container in which more than one item can be selected. NSAccessibility
	// reads "tag", the HTML element's name: a button tagged "summary" is a
	// disclosure triangle, and a combo box tagged "input" or "textarea" is one
	// that is typed into even while its Text is empty.
	Attributes map[string]string
}

// Relation ties a node to others.
type Relation struct {
	// Kind says what the targets are to the node. The zero value is no
	// relation, which bridges ignore.
	Kind RelationKind
	// Targets are the related nodes, in the order they are meant to be read.
	// Empty means none.
	Targets []NodeID
}

// RelationKind is the kind of a [Relation], named for the ARIA attribute that
// expresses it. The zero value is none of them.
type RelationKind uint8

// The kinds of relation.
const (
	// RelationLabelledBy: the targets name the node (aria-labelledby, an HTML
	// label or table caption).
	RelationLabelledBy RelationKind = iota + 1
	// RelationDescribedBy: the targets describe the node (aria-describedby).
	RelationDescribedBy
	// RelationControls: the node controls the targets (aria-controls).
	RelationControls
	// RelationErrorMessage: the targets say what is wrong with the node's
	// value (aria-errormessage).
	RelationErrorMessage
	// RelationDetails: the targets give details about the node (aria-details).
	RelationDetails
	// RelationFlowsTo: reading goes on at the targets (aria-flowto).
	RelationFlowsTo
)

// TextLine is one laid-out line of a node's Text.
type TextLine struct {
	// Start and End are the character offsets of the line in the node's Text,
	// End excluded; a line's End is the next line's Start.
	Start, End int
	// Bounds is the line's rectangle in window coordinates.
	Bounds Rect
	// Edges are the x coordinates between the characters, End-Start+1 of
	// them: character Start+i lies between Edges[i] and Edges[i+1], the first
	// of the two being the side it is read from. Nil means only the line's
	// rectangle is known.
	Edges []float64
}

// Range is the numeric value of a slider, progress bar or spin button.
type Range struct {
	// Value is the current value, Min and Max its bounds.
	Value, Min, Max float64
}

// HasRange reports whether the node carries a numeric value.
func (n *Node) HasRange() bool { return n.Range != nil }

// HasAction reports whether the node accepts a.
func (n *Node) HasAction(a Action) bool {
	for _, x := range n.Actions {
		if x == a {
			return true
		}
	}
	return false
}

// Table is what a table, row or cell says about its place, for tables whose
// rows are not all in the tree. Counts and indexes are -1 where unknown;
// indexes count from 0 and a span of 0 runs to the end.
type Table struct {
	// RowCount and ColumnCount are the size of the whole table.
	RowCount, ColumnCount int
	RowIndex, ColumnIndex int
	RowSpan, ColumnSpan   int
}

// Live is a live region's politeness, as ARIA's aria-live.
type Live uint8

const (
	// LiveDefault leaves it to the node's role.
	LiveDefault Live = iota
	// LiveOff does not announce changes.
	LiveOff
	// LivePolite announces them when the reader is idle.
	LivePolite
	// LiveAssertive announces them at once.
	LiveAssertive
)

var liveNames = [...]string{"Default", "Off", "Polite", "Assertive"}

// String returns "Default", "Off", "Polite" or "Assertive".
func (l Live) String() string {
	if int(l) < len(liveNames) {
		return liveNames[l]
	}
	return liveNames[0]
}

// ParseLive returns the politeness named s, as [Live.String] spells it.
func ParseLive(s string) (Live, bool) {
	for i, n := range liveNames {
		if n == s {
			return Live(i), true
		}
	}
	return LiveDefault, false
}

// ChildCount returns how many children id has in the provider's tree.
// Bridges walk the tree with it, as may a test of a provider.
func ChildCount(p Provider, id NodeID) int {
	n, ok := p.Node(id)
	if !ok {
		return 0
	}
	return len(n.Children)
}

// Child returns id's child at index, or 0 where there is none.
func Child(p Provider, id NodeID, index int) NodeID {
	n, ok := p.Node(id)
	if !ok || index < 0 || index >= len(n.Children) {
		return 0
	}
	return n.Children[index]
}

// IndexInParent returns id's position among its parent's children, or -1 for
// the root, an unknown node and one its parent does not list.
func IndexInParent(p Provider, id NodeID) int {
	n, ok := p.Node(id)
	if !ok || n.Parent == 0 {
		return -1
	}
	parent, ok := p.Node(n.Parent)
	if !ok {
		return -1
	}
	return slices.Index(parent.Children, id)
}
