package a11y

// NodeID identifies a node within one provider's tree. It is chosen by the
// application, is stable while the node exists and is never 0: 0 means "no
// node" wherever an ID is optional.
type NodeID int64

// Rect is a rectangle in window coordinates, in logical pixels, origin at the
// window content's top-left.
type Rect struct {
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
	// Value is the node's value as text: "5 of 10", a text field's content summary.
	Value string
	// Text is the full text of a text node, which a reader walks by character, word and line.
	Text string
	// Level is a heading's or tree item's depth, from 1; 0 is unset.
	Level int
	// States are the node's state flags.
	States States
	// Actions are the actions the node accepts.
	Actions []Action
	// Bounds is the node's rectangle in window coordinates.
	Bounds Rect
	// Number is the node's numeric value; nil when the node has no range.
	Number *float64
	// Minimum and Maximum bound Number.
	Minimum, Maximum float64
	// SelectionStart and SelectionEnd delimit the selected text in Text, as
	// character offsets; equal offsets are the caret.
	SelectionStart, SelectionEnd int
	// Children lists the child nodes in reading order.
	Children []NodeID
}

// HasRange reports whether the node carries a numeric value.
func (n *Node) HasRange() bool { return n.Number != nil }

// Float returns a pointer to v, for [Node.Number].
func Float(v float64) *float64 { return &v }

// HasAction reports whether the node accepts a.
func (n *Node) HasAction(a Action) bool {
	for _, x := range n.Actions {
		if x == a {
			return true
		}
	}
	return false
}
