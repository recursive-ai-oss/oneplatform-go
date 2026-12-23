package atspi

import (
	"strconv"
	"strings"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// The Selection and Image interfaces (AT-SPI2 Selection.xml and Image.xml),
// relations, and what the window that holds the bridge adds to it.

const (
	ifSelection = "org.a11y.atspi.Selection"
	ifImage     = "org.a11y.atspi.Image"
)

// windowClipboard is what a provider may offer beside its tree, for
// EditableText's copy, cut and paste. Both call back once the window's own
// goroutine has used the clipboard.
type windowClipboard interface {
	CopyToClipboard(text string, done func(ok bool))
	PasteFromClipboard(done func(text string, ok bool))
}

// windowActivity is what a provider may offer to say whether its window is
// the active one.
type windowActivity interface{ WatchWindowActive(func(active bool)) }

// setWindowActive raises the window events of AT-SPI2 (Event.Window).
func (b *Bridge) setWindowActive(on bool) {
	if b.inactive.Swap(!on) == !on {
		return
	}
	member, value := "Deactivate", int32(0)
	if on {
		member, value = "Activate", 1
	}
	title := dbus.Variant{Sig: "s", Value: b.o.title}
	b.emit(pathFrame, ifEventWin, member, "", 0, 0, title)
	b.emit(pathFrame, ifEventObj, "StateChanged", "active", value, 0, dbus.Variant{Sig: "i", Value: int32(0)})
}

// relationType is the AtspiRelationType of a relation, and reverse that of
// the same tie seen from its target (Core-AAM 1.2, "Relations").
func relationType(k a11y.RelationKind) (forward, reverse uint32) {
	switch k {
	case a11y.RelationLabelledBy:
		return 2, 1 // LABELLED_BY, LABEL_FOR
	case a11y.RelationControls:
		return 3, 4 // CONTROLLER_FOR, CONTROLLED_BY
	case a11y.RelationFlowsTo:
		return 10, 11 // FLOWS_TO, FLOWS_FROM
	case a11y.RelationDescribedBy:
		return 18, 17 // DESCRIBED_BY, DESCRIPTION_FOR
	case a11y.RelationDetails:
		return 19, 20 // DETAILS, DETAILS_FOR
	case a11y.RelationErrorMessage:
		return 21, 22 // ERROR_MESSAGE, ERROR_FOR
	}
	return 0, 0
}

// sources returns the index of relations by target, built once until the
// application reports a change.
func (b *Bridge) sources() map[a11y.NodeID][]a11ytree.Source {
	b.mu.Lock()
	s, gen := b.from, b.gen
	b.mu.Unlock()
	if s != nil {
		return s
	}
	s = a11ytree.Sources(b.prov)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen == gen {
		b.from = s
	}
	return s
}

// relationSet answers Accessible.GetRelationSet for a node: its own relations,
// then those that point at it.
func (b *Bridge) relationSet(id a11y.NodeID) []dbus.Struct {
	var order []uint32
	targets := map[uint32][]a11y.NodeID{}
	add := func(t uint32, to a11y.NodeID) {
		if _, ok := b.prov.Node(to); !ok || t == 0 {
			return
		}
		if targets[t] == nil {
			order = append(order, t)
		}
		targets[t] = append(targets[t], to)
	}
	n, _ := b.prov.Node(id)
	for _, r := range n.Relations {
		t, _ := relationType(r.Kind)
		for _, to := range r.Targets {
			add(t, to)
		}
	}
	for _, s := range b.sources()[id] {
		_, t := relationType(s.Kind)
		add(t, s.ID)
	}
	out := []dbus.Struct{}
	for _, t := range order {
		var rs []ref
		for _, to := range targets[t] {
			rs = append(rs, b.refOf(to))
		}
		out = append(out, dbus.Struct{t, refs(rs)})
	}
	return out
}

// objectAttributes adds the attributes Core-AAM 1.2 gives a node.
func objectAttributes(n *a11y.Node, m map[string]string) {
	for name, v := range map[string]int{"posinset": n.PosInSet, "setsize": n.SetSize} {
		if v != 0 {
			m[name] = strconv.Itoa(v)
		}
	}
	for name, v := range map[string]string{"roledescription": n.RoleDescription, "keyshortcuts": n.Shortcut, "current": n.Current} {
		if v != "" {
			m[name] = v
		}
	}
	if n.States.Has(a11y.StateHasPopup) {
		m["haspopup"] = "true"
	}
}

// textAttributes are the text attributes known of a whole node.
func textAttributes(n *a11y.Node) map[string]string {
	m := map[string]string{}
	if n.Language != "" {
		m["language"] = n.Language
	}
	return m
}

// locale turns a BCP 47 tag into the form of a locale name.
func locale(tag string) string { return strings.ReplaceAll(tag, "-", "_") }

func (b *Bridge) selectionIface(id a11y.NodeID) dbus.Interface {
	node := func() (a11y.Node, error) {
		n, ok := b.prov.Node(id)
		if !ok || !a11ytree.IsSelectionContainer(n.Role) {
			return n, errGone(id)
		}
		return n, nil
	}
	// press toggles an item as a person's click does.
	press := func(c a11y.NodeID) bool {
		n, ok := b.prov.Node(c)
		return ok && n.HasAction(a11y.ActionPress) && b.prov.Perform(c, a11y.ActionPress, a11y.ActionArgs{})
	}
	choose := func(c a11y.NodeID) bool {
		n, ok := b.prov.Node(c)
		return ok && (a11ytree.Picked(&n) || press(c))
	}
	// drop deselects, which only a container with several selections can.
	drop := func(container *a11y.Node, c a11y.NodeID) bool {
		n, ok := b.prov.Node(c)
		return ok && a11ytree.Picked(&n) && a11ytree.Multiselectable(container) && press(c)
	}
	// byIndex runs f on the item a method's index names.
	byIndex := func(name string, selected bool, f func(container *a11y.Node, c a11y.NodeID) bool) dbus.Method {
		return dbus.Method{Name: name, In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "b")}, Handler: func(c *dbus.Message) ([]any, error) {
			var i int32
			if err := c.Store(&i); err != nil {
				return nil, badArg("%s: %v", c.Member, err)
			}
			n, err := node()
			if err != nil {
				return nil, err
			}
			list := n.Children
			if selected {
				list = a11ytree.Selected(b.prov, id)
			}
			if i < 0 || int(i) >= len(list) {
				return []any{false}, nil
			}
			return []any{f(&n, list[i])}, nil
		}}
	}
	all := func(name string, f func(n *a11y.Node) bool) dbus.Method {
		return dbus.Method{Name: name, Out: []dbus.Arg{arg("", "b")}, Handler: func(*dbus.Message) ([]any, error) {
			n, err := node()
			if err != nil {
				return nil, err
			}
			return []any{f(&n)}, nil
		}}
	}
	return dbus.Interface{
		Name: ifSelection,
		Properties: []dbus.Property{{Name: "NSelectedChildren", Signature: "i", Get: func() (any, error) {
			_, err := node()
			return int32(len(a11ytree.Selected(b.prov, id))), err
		}}},
		Methods: []dbus.Method{
			{Name: "GetSelectedChild", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "(so)")}, Handler: func(c *dbus.Message) ([]any, error) {
				var i int32
				if err := c.Store(&i); err != nil {
					return nil, badArg("GetSelectedChild: %v", err)
				}
				if _, err := node(); err != nil {
					return nil, err
				}
				l := a11ytree.Selected(b.prov, id)
				if i < 0 || int(i) >= len(l) {
					return []any{nullRef.wire()}, nil
				}
				return []any{b.refOf(l[i]).wire()}, nil
			}},
			byIndex("SelectChild", false, func(_ *a11y.Node, c a11y.NodeID) bool { return choose(c) }),
			byIndex("DeselectSelectedChild", true, drop),
			byIndex("DeselectChild", false, drop),
			byIndex("IsChildSelected", false, func(_ *a11y.Node, c a11y.NodeID) bool {
				n, _ := b.prov.Node(c)
				return a11ytree.Picked(&n)
			}),
			all("SelectAll", func(n *a11y.Node) bool {
				if !a11ytree.Multiselectable(n) {
					return false
				}
				ok := true
				for _, c := range n.Children {
					ok = choose(c) && ok
				}
				return ok
			}),
			all("ClearSelection", func(n *a11y.Node) bool {
				if !a11ytree.Multiselectable(n) {
					return false
				}
				ok := true
				for _, c := range a11ytree.Selected(b.prov, id) {
					ok = drop(n, c) && ok
				}
				return ok
			}),
		},
	}
}

// imageIface serves an image's place and its description.
func (b *Bridge) imageIface(id a11y.NodeID) dbus.Interface {
	extents := func(coord uint32) [4]int32 {
		n, _ := b.prov.Node(id)
		dx, dy := b.windowOrigin(coord)
		return rect32(n.Bounds, dx, dy)
	}
	str := func(f func(n *a11y.Node) string) func() (any, error) {
		return func() (any, error) {
			n, ok := b.prov.Node(id)
			if !ok {
				return nil, errGone(id)
			}
			return f(&n), nil
		}
	}
	// place answers a method that takes a coordinate type.
	place := func(name string, out []dbus.Arg, f func(e [4]int32) []any) dbus.Method {
		return dbus.Method{Name: name, In: []dbus.Arg{arg("coord_type", "u")}, Out: out, Handler: func(c *dbus.Message) ([]any, error) {
			var t uint32
			if err := c.Store(&t); err != nil {
				return nil, badArg("%s: %v", c.Member, err)
			}
			return f(extents(t)), nil
		}}
	}
	return dbus.Interface{
		Name: ifImage,
		Properties: []dbus.Property{
			{Name: "ImageDescription", Signature: "s", Get: str(func(n *a11y.Node) string { return n.Description })},
			{Name: "ImageLocale", Signature: "s", Get: str(func(n *a11y.Node) string { return locale(n.Language) })},
		},
		Methods: []dbus.Method{
			place("GetImageExtents", []dbus.Arg{arg("", "(iiii)")}, func(e [4]int32) []any { return []any{dbus.Struct{e[0], e[1], e[2], e[3]}} }),
			place("GetImagePosition", []dbus.Arg{arg("x", "i"), arg("y", "i")}, func(e [4]int32) []any { return []any{e[0], e[1]} }),
			{Name: "GetImageSize", Out: []dbus.Arg{arg("width", "i"), arg("height", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				e := extents(1)
				return []any{e[2], e[3]}, nil
			}},
		},
	}
}
