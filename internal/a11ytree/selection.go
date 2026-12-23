package a11ytree

import "recursiveai.org/go/oneplatform/a11y"

// maxWalk bounds the nodes one question visits.
const maxWalk = 1 << 16

// IsSelectionContainer reports whether items are selected in nodes of the role
// (WAI-ARIA 1.2: the composite roles with selectable children).
func IsSelectionContainer(r a11y.Role) bool {
	switch r {
	case a11y.RoleListBox, a11y.RoleTabList, a11y.RoleTree, a11y.RoleRadioGroup, a11y.RoleTable:
		return true
	}
	return false
}

// SelectionContainer returns the container a node is selected in.
func SelectionContainer(p a11y.Provider, id a11y.NodeID) (a11y.NodeID, bool) {
	n, ok := p.Node(id)
	for range maxTableDepth {
		if !ok || n.Parent == 0 {
			break
		}
		id = n.Parent
		if n, ok = p.Node(id); ok && IsSelectionContainer(n.Role) {
			return id, true
		}
	}
	return 0, false
}

// Selected lists the selected items of a container in reading order, looking
// through groups and tree items but not into nested containers.
func Selected(p a11y.Provider, container a11y.NodeID) []a11y.NodeID {
	var out []a11y.NodeID
	seen := map[a11y.NodeID]bool{container: true}
	var walk func(id a11y.NodeID, depth int)
	walk = func(id a11y.NodeID, depth int) {
		n, ok := p.Node(id)
		if !ok {
			return
		}
		for _, c := range n.Children {
			k, ok := p.Node(c)
			if !ok || seen[c] || len(seen) > maxWalk {
				continue
			}
			seen[c] = true
			if Picked(&k) {
				out = append(out, c)
			}
			if !IsSelectionContainer(k.Role) && depth < maxTableDepth {
				walk(c, depth+1)
			}
		}
	}
	walk(container, 0)
	return out
}

// Picked reports whether a node counts as selected in its container: a radio
// button is by being checked.
func Picked(n *a11y.Node) bool {
	return n.States.Has(a11y.StateSelected) || n.Role == a11y.RoleRadioButton && n.States.Has(a11y.StateChecked)
}

// Multiselectable reports whether a container says more than one of its items
// can be selected.
func Multiselectable(n *a11y.Node) bool { return n.Attributes["multiselectable"] == "true" }

// Source is a node that points at another, and how.
type Source struct {
	Kind a11y.RelationKind
	ID   a11y.NodeID
}

// Sources indexes the relations of the whole tree by their targets.
func Sources(p a11y.Provider) map[a11y.NodeID][]Source {
	out := map[a11y.NodeID][]Source{}
	seen := map[a11y.NodeID]bool{}
	stack := []a11y.NodeID{p.Root()}
	for len(stack) > 0 && len(seen) < maxWalk {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		n, ok := p.Node(id)
		if !ok {
			continue
		}
		for _, r := range n.Relations {
			for _, t := range r.Targets {
				out[t] = append(out[t], Source{r.Kind, id})
			}
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			stack = append(stack, n.Children[i])
		}
	}
	return out
}

// Targets returns the targets a node has of one kind.
func Targets(n *a11y.Node, kind a11y.RelationKind) []a11y.NodeID {
	for _, r := range n.Relations {
		if r.Kind == kind {
			return r.Targets
		}
	}
	return nil
}
