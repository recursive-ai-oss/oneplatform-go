package atspi

import (
	"slices"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
)

// Notify raises the AT-SPI2 events for a change the application made. It does
// nothing while no assistive technology is attached. The tree the provider
// serves must already show the change.
//
// The events, by kind: focus is object:state-changed:focused plus the focus
// event; name and value are object:property-change with accessible-name and
// accessible-value; states is one object:state-changed per flag that changed;
// selection is object:text-selection-changed (and text-caret-moved for a
// caret); structure is object:children-changed for each child added or
// removed, or an add of every child when the application cannot say what
// changed; announce is object:announcement with the text.
func (b *Bridge) Notify(n a11y.Notification) {
	if !b.active.Load() {
		return
	}
	switch n.Kind {
	case a11y.NotifyAnnounce:
		path := nodePath(b.prov.Root())
		if n.Node > 0 {
			path = nodePath(n.Node)
		}
		b.export(rootOr(n.Node, b.prov.Root()))
		b.emit(path, ifEventObj, "Announcement", "", int32(n.Priority)+1, 0, dbus.Variant{Sig: "s", Value: n.Text})
		return
	}
	node, ok := b.prov.Node(n.Node)
	if !ok || n.Node <= 0 {
		return
	}
	b.export(n.Node)
	path := nodePath(n.Node)
	zero := dbus.Variant{Sig: "i", Value: int32(0)}
	switch n.Kind {
	case a11y.NotifyFocus:
		b.emit(path, ifEventObj, "StateChanged", "focused", 1, 0, zero)
		b.emit(path, ifEventFocus, "Focus", "", 0, 0, zero)
		b.mu.Lock()
		b.states[n.Node] = stateBits(&node, true)
		b.mu.Unlock()
	case a11y.NotifyName:
		b.emit(path, ifEventObj, "PropertyChange", "accessible-name", 0, 0, dbus.Variant{Sig: "s", Value: node.Name})
	case a11y.NotifyValue:
		var v dbus.Variant
		if node.HasRange() {
			v = dbus.Variant{Sig: "d", Value: *node.Number}
		} else {
			v = dbus.Variant{Sig: "s", Value: node.Value}
		}
		b.emit(path, ifEventObj, "PropertyChange", "accessible-value", 0, 0, v)
	case a11y.NotifyStates:
		now := stateBits(&node, b.prov.Focused() == n.Node)
		b.mu.Lock()
		old, seen := b.states[n.Node]
		b.states[n.Node] = now
		b.mu.Unlock()
		if !seen {
			old = 0
		}
		for i, name := range stateNames {
			m := bit(i)
			if (old^now)&m != 0 {
				on := int32(0)
				if now&m != 0 {
					on = 1
				}
				b.emit(path, ifEventObj, "StateChanged", name, on, 0, zero)
			}
		}
	case a11y.NotifySelection:
		b.emit(path, ifEventObj, "TextSelectionChanged", "", 0, 0, zero)
		if node.SelectionStart == node.SelectionEnd {
			b.emit(path, ifEventObj, "TextCaretMoved", "", int32(node.SelectionEnd), 0, zero)
		}
	case a11y.NotifyStructure:
		b.structure(n.Node, &node)
	}
}

func rootOr(id, root a11y.NodeID) a11y.NodeID {
	if id > 0 {
		return id
	}
	return root
}

// structure emits children-changed for a node: removals first, then
// additions, with the child's index. When the lists are equal the application
// only said "something changed", and every child is announced again.
func (b *Bridge) structure(id a11y.NodeID, node *a11y.Node) {
	b.mu.Lock()
	old := slices.Clone(b.kids[id])
	b.mu.Unlock()
	now := make([]a11y.NodeID, 0, len(node.Children))
	for _, c := range node.Children {
		if _, ok := b.prov.Node(c); ok {
			now = append(now, c)
		}
	}
	path := nodePath(id)
	same := slices.Equal(old, now)
	for i, c := range old {
		if !slices.Contains(now, c) {
			b.emit(path, ifEventObj, "ChildrenChanged", "remove", int32(i), 0, dbus.Variant{Sig: "(so)", Value: ref{b.conn.UniqueName(), nodePath(c)}.wire()})
		}
	}
	for i, c := range now {
		if same || !slices.Contains(old, c) {
			b.emit(path, ifEventObj, "ChildrenChanged", "add", int32(i), 0, dbus.Variant{Sig: "(so)", Value: b.refOf(c).wire()})
		}
	}
	b.mu.Lock()
	b.kids[id] = now
	// Drop the objects of nodes the provider no longer has.
	for c := range b.exported {
		if _, ok := b.prov.Node(c); !ok {
			b.conn.Unexport(nodePath(c))
			delete(b.exported, c)
			delete(b.states, c)
			delete(b.kids, c)
		}
	}
	b.mu.Unlock()
}

var _ a11y.Notifier = (*Bridge)(nil)
