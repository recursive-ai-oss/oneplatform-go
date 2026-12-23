package nsaccess

import (
	"cmp"

	"recursiveai.org/go/oneplatform/a11y"
)

// MaxPending bounds the notifications held until the next flush. Beyond it the
// oldest is dropped.
const MaxPending = 4096

// maxDepth bounds a walk up the tree, so a provider with a cycle cannot hang
// the bridge.
const maxDepth = 256

// Add appends n to the pending notifications. Repeats are merged, only the
// last focus change is kept, and every announcement stays in order, as does
// every change of a live region that says something else.
func Add(q []a11y.Notification, n a11y.Notification) []a11y.Notification {
	switch n.Kind {
	case a11y.NotifyAnnounce:
	case a11y.NotifyFocus:
		for i := range q {
			if q[i].Kind == a11y.NotifyFocus {
				q = append(q[:i], q[i+1:]...)
				break
			}
		}
	default:
		for _, o := range q {
			if o.Kind == n.Kind && o.Node == n.Node && (n.Kind != a11y.NotifyLiveRegion || o.Text == n.Text) {
				return q
			}
		}
	}
	if len(q) >= MaxPending {
		q = q[1:]
	}
	return append(q, n)
}

// Merge drops the name, value, state and selection changes of nodes that a
// pending structure change covers. parent answers a node's parent, or 0.
func Merge(q []a11y.Notification, parent func(a11y.NodeID) a11y.NodeID) []a11y.Notification {
	changed := map[a11y.NodeID]bool{}
	for _, n := range q {
		if n.Kind == a11y.NotifyStructure {
			changed[n.Node] = true
		}
	}
	if len(changed) == 0 {
		return q
	}
	covered := func(id a11y.NodeID) bool {
		for i := 0; id != 0 && i < maxDepth; i++ {
			id = parent(id)
			if changed[id] && id != 0 {
				return true
			}
		}
		return false
	}
	out := q[:0]
	for _, n := range q {
		switch n.Kind {
		case a11y.NotifyName, a11y.NotifyValue, a11y.NotifyStates, a11y.NotifySelection:
			if covered(n.Node) {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

// Post is one notification to raise: its AX name, and whether it is raised on
// the node's parent.
type Post struct {
	Name     string
	OnParent bool
}

// Posts returns the notifications a change of kind raises for a node, which
// may be nil when the provider no longer has it. Announcements are not node
// notifications and answer nothing.
func Posts(kind a11y.NotificationKind, n *a11y.Node) []Post {
	switch kind {
	case a11y.NotifyFocus:
		return []Post{{Name: "AXFocusedUIElementChanged"}}
	case a11y.NotifyStructure:
		return []Post{{Name: "AXLayoutChanged"}}
	case a11y.NotifyName:
		return []Post{{Name: "AXTitleChanged"}}
	case a11y.NotifyValue:
		return []Post{{Name: "AXValueChanged"}}
	case a11y.NotifySelection:
		return []Post{{Name: "AXSelectedTextChanged"}}
	case a11y.NotifyStates:
		if n == nil {
			return nil
		}
		var out []Post
		if Checkable(n) || n.Role == a11y.RoleTab {
			out = append(out, Post{Name: "AXValueChanged"})
		}
		if n.States.Has(a11y.StateExpandable) {
			name := "AXRowCollapsed"
			if n.States.Has(a11y.StateExpanded) {
				name = "AXRowExpanded"
			}
			out = append(out, Post{Name: name})
		}
		if n.States.Has(a11y.StateSelectable) || n.States.Has(a11y.StateSelected) {
			out = append(out, Post{Name: "AXSelectedChildrenChanged", OnParent: true})
		}
		return out
	}
	return nil
}

// The values of NSAccessibilityPriorityLevel used for announcements
// (NSAccessibilityConstants.h: medium and high).
const (
	priorityMedium = 50
	priorityHigh   = 90
)

// AnnouncementPriority is the AXPriorityKey of an announcement.
func AnnouncementPriority(p a11y.Priority) int {
	if p == a11y.PriorityAssertive {
		return priorityHigh
	}
	return priorityMedium
}

// Announcement is what a notification has VoiceOver say: the text of an
// announcement, or what a live region says now. NSAccessibility has no live
// regions, so their changes are announced. node may be nil.
func Announcement(n a11y.Notification, node *a11y.Node) (text string, p a11y.Priority, ok bool) {
	switch n.Kind {
	case a11y.NotifyAnnounce:
		return n.Text, n.Priority, true
	case a11y.NotifyLiveRegion:
		if node == nil || node.Live == a11y.LiveOff || node.States.Has(a11y.StatePassword) {
			return "", 0, false
		}
		text = cmp.Or(n.Text, node.Value, node.Text, node.Name)
		if node.Live == a11y.LiveAssertive || node.Live == a11y.LiveDefault && node.Role == a11y.RoleAlert {
			p = a11y.PriorityAssertive
		}
		return text, p, text != ""
	}
	return "", 0, false
}
