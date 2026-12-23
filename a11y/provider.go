package a11y

import (
	"recursiveai.org/go/oneplatform/internal/errs"
)

// ErrUnsupported is returned where the platform has no accessibility bridge.
var ErrUnsupported = errs.Unsupported("a11y: no accessibility bridge on this platform")

// ErrUnavailable is returned when the platform's accessibility service cannot
// be reached, for instance when there is no accessibility bus.
var ErrUnavailable = errs.Unsupported("a11y: accessibility service unavailable")

// Provider serves an application's accessibility tree. A bridge calls it only
// when an assistive technology is attached, from goroutines of its own or, on
// macOS, from the main goroutine while the application pumps events, so
// implementations must be safe for concurrent use. They must not block.
type Provider interface {
	// Root returns the ID of the root node.
	Root() NodeID
	// Node returns the node with the ID, or false when there is none.
	Node(id NodeID) (Node, bool)
	// Focused returns the node that has keyboard focus, or 0.
	Focused() NodeID
	// HitTest returns the deepest node at the point, in window coordinates,
	// or 0.
	HitTest(x, y float64) NodeID
	// Perform carries out an action requested by an assistive technology and
	// reports whether the node accepted it. It is called off the application's
	// own goroutine; an application typically queues the request there.
	Perform(id NodeID, action Action, args ActionArgs) bool
}

// ActionArgs are the arguments of an action request.
type ActionArgs struct {
	// Text is the new value of [ActionSetValue] on a text node.
	Text string
	// Number is the new value of [ActionSetValue] on a range node; HasNumber says it is set.
	Number    float64
	HasNumber bool
	// Start and End are the range of [ActionSetSelection], in characters.
	Start, End int
}

// NotificationKind says what changed.
type NotificationKind uint8

// The kinds of notification.
const (
	// NotifyFocus reports that keyboard focus moved to the node.
	NotifyFocus NotificationKind = iota
	// NotifyName reports a new name.
	NotifyName
	// NotifyValue reports a new value or number.
	NotifyValue
	// NotifyStates reports new state flags.
	NotifyStates
	// NotifySelection reports a new text selection or caret.
	NotifySelection
	// NotifyStructure reports that the node's children changed.
	NotifyStructure
	// NotifyAnnounce asks assistive technology to speak Text; the node is optional.
	NotifyAnnounce
	// NotifyLiveRegion says the content of a live region changed.
	NotifyLiveRegion
	// NotifyText reports that the node's text changed: at Offset (in runes)
	// Removed was taken out and Text put in.
	NotifyText
)

var kindNames = [...]string{"focus", "name", "value", "states", "selection", "structure", "announce", "live-region", "text"}

// String returns "focus", "name", "value", "states", "selection", "structure",
// "announce", "live-region" or "text".
func (k NotificationKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "NotificationKind(" + itoa(int(k)) + ")"
}

// ParseNotificationKind returns the kind named s, spelled as
// [NotificationKind.String] does.
func ParseNotificationKind(s string) (NotificationKind, bool) {
	for i, n := range kindNames {
		if n == s {
			return NotificationKind(i), true
		}
	}
	return 0, false
}

// Priority is how urgently an announcement is spoken.
type Priority uint8

// The announcement priorities.
const (
	// PriorityPolite waits for the reader to finish what it is saying.
	PriorityPolite Priority = iota
	// PriorityAssertive interrupts the reader.
	PriorityAssertive
)

// String returns "Polite" or "Assertive".
func (p Priority) String() string {
	if p == PriorityAssertive {
		return "Assertive"
	}
	return "Polite"
}

// Notification tells a bridge that the tree changed. The bridge reads the new
// state from the [Provider], so the application updates its tree first and
// notifies after.
type Notification struct {
	// Kind says what changed.
	Kind NotificationKind
	// Node is the node concerned; 0 for an announcement not tied to a node.
	Node NodeID
	// Text is the announcement's text for [NotifyAnnounce] and the inserted
	// text for [NotifyText].
	Text string
	// Offset and Removed describe a [NotifyText] change.
	Offset  int
	Removed string
	// Priority is the announcement's urgency.
	Priority Priority
}

// Notifier is what a bridge offers an application.
type Notifier interface {
	// Notify reports a change. It is safe for concurrent use and does nothing
	// while no assistive technology is attached.
	Notify(Notification)
	// Active reports whether an assistive technology is attached.
	Active() bool
}
