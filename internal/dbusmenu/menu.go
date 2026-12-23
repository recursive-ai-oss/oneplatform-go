// Package dbusmenu serves a menu as a com.canonical.dbusmenu object, which the
// tray and the global menu bar are drawn from.
package dbusmenu

import (
	"slices"
	"strings"
	"sync"
	"unicode"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/accel"
	"recursiveai.org/go/oneplatform/menu"
)

// Iface is the interface a menu is served under.
const Iface = "com.canonical.dbusmenu"

func sv(s string) dbus.Variant { return dbus.Variant{Sig: "s", Value: s} }
func bv(b bool) dbus.Variant   { return dbus.Variant{Sig: "b", Value: b} }

// BarItems is the tree of a menu bar: each title is a submenu, even while it is
// empty.
func BarItems(menus []menu.Menu) []menu.Item {
	out := make([]menu.Item, len(menus))
	for i, m := range menus {
		out[i] = menu.Item{Label: m.Title, Children: slices.Clone(m.Items)}
	}
	return out
}

// menuNode is the live form of an item: the integer id the dbusmenu protocol
// addresses it by, and its children.
type menuNode struct {
	id       int32
	item     menu.Item
	children []*menuNode
	submenu  bool // a menu bar title, which opens even while empty
}

// Menu is the state behind one com.canonical.dbusmenu object.
type Menu struct {
	mu      sync.Mutex
	rev     uint32
	root    *menuNode
	byID    map[int32]*menuNode
	ids     map[string]int32 // user id to protocol id, stable across replacements
	next    int32
	onClick func(id string)
	bar     bool // the top items are the titles of a menu bar
}

func New(items []menu.Item, bar bool, onClick func(string)) *Menu {
	m := &Menu{bar: bar, onClick: onClick, ids: map[string]int32{}, next: 1}
	m.Set(items)
	return m
}

// Set replaces the whole tree and returns the new revision.
func (m *Menu) Set(items []menu.Item) uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	byID := map[int32]*menuNode{}
	used := map[int32]bool{0: true}
	var build func(items []menu.Item) []*menuNode
	build = func(items []menu.Item) []*menuNode {
		out := make([]*menuNode, 0, len(items))
		for _, it := range items {
			id, ok := m.ids[it.ID]
			if it.ID == "" || !ok || used[id] {
				id = m.next
				m.next++
				if it.ID != "" && !ok {
					m.ids[it.ID] = id
				}
			}
			used[id] = true
			n := &menuNode{id: id, item: it}
			n.children = build(it.Children)
			byID[id] = n
			out = append(out, n)
		}
		return out
	}
	root := &menuNode{id: 0}
	root.children = build(items)
	if m.bar {
		for _, n := range root.children {
			n.submenu = true
		}
	}
	byID[0] = root
	m.root, m.byID = root, byID
	m.rev++
	return m.rev
}

// dbusLabel writes a label as com.canonical.dbusmenu marks it: a single
// underscore marks the mnemonic and "__" is a literal underscore.
func dbusLabel(s string) string {
	var b strings.Builder
	marked := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			switch {
			case i+1 < len(s) && s[i+1] == '&':
				b.WriteByte('&')
				i++
			case !marked && i+1 < len(s) && s[i+1] != '_':
				b.WriteByte('_')
				marked = true
			}
		case '_':
			b.WriteString("__")
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// props builds the property dictionary of a node; names limits it (empty
// means all).
func (n *menuNode) props(names []string) map[string]dbus.Variant {
	all := map[string]dbus.Variant{}
	if n.id == 0 {
		all["children-display"] = sv("submenu")
		return pick(all, names)
	}
	it := n.item
	if it.Kind == menu.Separator {
		all["type"] = sv("separator")
		if it.Hidden {
			all["visible"] = bv(false)
		}
		return pick(all, names)
	}
	all["label"] = sv(dbusLabel(it.Label))
	if it.Disabled {
		all["enabled"] = bv(false)
	}
	if it.Hidden {
		all["visible"] = bv(false)
	}
	if it.Icon != "" {
		all["icon-name"] = sv(it.Icon)
	}
	if it.Kind == menu.Check || it.Kind == menu.Radio {
		all["toggle-type"] = sv("checkmark")
		if it.Kind == menu.Radio {
			all["toggle-type"] = sv("radio")
		}
		state := int32(0)
		if it.Checked {
			state = 1
		}
		all["toggle-state"] = dbus.Variant{Sig: "i", Value: state}
	}
	if len(it.Children) > 0 || n.submenu {
		all["children-display"] = sv("submenu")
	}
	if keys := parseShortcut(it.Shortcut); keys != nil {
		all["shortcut"] = dbus.Variant{Sig: "aas", Value: [][]string{keys}}
	}
	return pick(all, names)
}

func pick(all map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		return all
	}
	out := map[string]dbus.Variant{}
	for _, n := range names {
		if v, ok := all[n]; ok {
			out[n] = v
		}
	}
	return out
}

// parseShortcut turns "Ctrl+Shift+S" into the dbusmenu key list
// ["Control","Shift","S"]: modifiers by their dbusmenu names, then one key.
// "Ctrl++" names the plus key. It returns nil for text that is not that
// shape.
func parseShortcut(s string) []string {
	mods, key, ok := accel.Split(strings.TrimSpace(s))
	if !ok {
		return nil
	}
	var out []string
	for _, m := range mods {
		switch m {
		case accel.Ctrl:
			out = append(out, "Control")
		case accel.Alt:
			out = append(out, "Alt")
		case accel.Shift:
			out = append(out, "Shift")
		case accel.Super:
			out = append(out, "Super")
		default:
			return nil
		}
	}
	if key == "+" {
		key = "plus"
	}
	if r := []rune(key); len(r) == 1 && unicode.IsLetter(r[0]) {
		key = strings.ToUpper(key)
	}
	for _, c := range key {
		if c < 0x20 || c == 0x7f || c == '+' {
			return nil
		}
	}
	return append(out, key)
}

// layoutNode is the (ia{sv}av) a GetLayout reply is made of; its children
// are variants holding the same structure.
type layoutNode struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// layout returns the subtree below parent to the given depth (-1 for all
// levels, 0 for the node alone). ok is false for an unknown id.
func (m *Menu) layout(parent, depth int32, names []string) (rev uint32, node layoutNode, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, ok := m.byID[parent]
	if !ok {
		return 0, layoutNode{}, false
	}
	return m.rev, buildLayout(n, depth, names), true
}

func buildLayout(n *menuNode, depth int32, names []string) layoutNode {
	out := layoutNode{ID: n.id, Props: n.props(names), Children: []dbus.Variant{}}
	if depth == 0 {
		return out
	}
	if depth > 0 {
		depth--
	}
	for _, c := range n.children {
		out.Children = append(out.Children, dbus.Variant{Sig: "(ia{sv}av)", Value: buildLayout(c, depth, names)})
	}
	return out
}

// groupProps returns (id, props) for the given ids, or for every item when
// ids is empty; unknown ids are left out.
func (m *Menu) groupProps(ids []int32, names []string) []groupItem {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []groupItem{}
	if len(ids) == 0 {
		var walk func(n *menuNode)
		walk = func(n *menuNode) {
			out = append(out, groupItem{n.id, n.props(names)})
			for _, c := range n.children {
				walk(c)
			}
		}
		walk(m.root)
		return out
	}
	for _, id := range ids {
		if n, ok := m.byID[id]; ok {
			out = append(out, groupItem{n.id, n.props(names)})
		}
	}
	return out
}

type groupItem struct {
	ID    int32
	Props map[string]dbus.Variant
}

// event handles one dbusmenu Event; it reports false for an unknown id.
func (m *Menu) event(id int32, kind string) bool {
	m.mu.Lock()
	n, ok := m.byID[id]
	var user string
	click := false
	if ok && kind == "clicked" && n.id != 0 {
		it := n.item
		if it.Kind != menu.Separator && !it.Disabled && len(n.children) == 0 {
			user, click = it.ID, true
		}
	}
	cb := m.onClick
	m.mu.Unlock()
	if click && cb != nil {
		cb(user)
	}
	return ok
}

// menuEvent is one element of an EventGroup call, (isvu).
type menuEvent struct {
	ID    int32
	Kind  string
	Data  dbus.Variant
	Stamp uint32
}

// menuInterface builds the com.canonical.dbusmenu interface (version 3).
func (m *Menu) Interface() dbus.Interface {
	bad := func(text string) error { return &dbus.Error{Name: dbus.ErrorNameInvalidArgs, Text: text} }
	return dbus.Interface{
		Name: Iface,
		Methods: []dbus.Method{
			{Name: "GetLayout",
				In:  []dbus.Arg{{Name: "parentId", Signature: "i"}, {Name: "recursionDepth", Signature: "i"}, {Name: "propertyNames", Signature: "as"}},
				Out: []dbus.Arg{{Name: "revision", Signature: "u"}, {Name: "layout", Signature: "(ia{sv}av)"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var parent, depth int32
					var names []string
					if err := call.Store(&parent, &depth, &names); err != nil {
						return nil, bad("GetLayout(i, i, as)")
					}
					rev, node, ok := m.layout(parent, depth, names)
					if !ok {
						return nil, bad("unknown menu item")
					}
					return []any{rev, node}, nil
				}},
			{Name: "GetGroupProperties",
				In:  []dbus.Arg{{Name: "ids", Signature: "ai"}, {Name: "propertyNames", Signature: "as"}},
				Out: []dbus.Arg{{Name: "properties", Signature: "a(ia{sv})"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var ids []int32
					var names []string
					if err := call.Store(&ids, &names); err != nil {
						return nil, bad("GetGroupProperties(ai, as)")
					}
					return []any{m.groupProps(ids, names)}, nil
				}},
			{Name: "GetProperty",
				In:  []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "name", Signature: "s"}},
				Out: []dbus.Arg{{Name: "value", Signature: "v"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					var name string
					if err := call.Store(&id, &name); err != nil {
						return nil, bad("GetProperty(i, s)")
					}
					g := m.groupProps([]int32{id}, []string{name})
					if len(g) == 0 || len(g[0].Props) == 0 {
						return nil, bad("no such property")
					}
					return []any{g[0].Props[name]}, nil
				}},
			{Name: "Event",
				In: []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "eventId", Signature: "s"}, {Name: "data", Signature: "v"}, {Name: "timestamp", Signature: "u"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					var kind string
					var data dbus.Variant
					var ts uint32
					if err := call.Store(&id, &kind, &data, &ts); err != nil {
						return nil, bad("Event(i, s, v, u)")
					}
					if !m.event(id, kind) {
						return nil, bad("unknown menu item")
					}
					return nil, nil
				}},
			{Name: "EventGroup",
				In:  []dbus.Arg{{Name: "events", Signature: "a(isvu)"}},
				Out: []dbus.Arg{{Name: "idErrors", Signature: "ai"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var evs []menuEvent
					if err := call.Store(&evs); err != nil {
						return nil, bad("EventGroup(a(isvu))")
					}
					errs := []int32{}
					for _, e := range evs {
						if !m.event(e.ID, e.Kind) {
							errs = append(errs, e.ID)
						}
					}
					return []any{errs}, nil
				}},
			{Name: "AboutToShow",
				In:  []dbus.Arg{{Name: "id", Signature: "i"}},
				Out: []dbus.Arg{{Name: "needUpdate", Signature: "b"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var id int32
					if err := call.Store(&id); err != nil {
						return nil, bad("AboutToShow(i)")
					}
					return []any{false}, nil
				}},
			{Name: "AboutToShowGroup",
				In:  []dbus.Arg{{Name: "ids", Signature: "ai"}},
				Out: []dbus.Arg{{Name: "updatesNeeded", Signature: "ai"}, {Name: "idErrors", Signature: "ai"}},
				Handler: func(call *dbus.Message) ([]any, error) {
					var ids []int32
					if err := call.Store(&ids); err != nil {
						return nil, bad("AboutToShowGroup(ai)")
					}
					errs := []int32{}
					for _, id := range ids {
						if len(m.groupProps([]int32{id}, nil)) == 0 {
							errs = append(errs, id)
						}
					}
					return []any{[]int32{}, errs}, nil
				}},
		},
		Signals: []dbus.Signal{
			{Name: "ItemsPropertiesUpdated", Args: []dbus.Arg{{Name: "updatedProps", Signature: "a(ia{sv})"}, {Name: "removedProps", Signature: "a(ias)"}}},
			{Name: "LayoutUpdated", Args: []dbus.Arg{{Name: "revision", Signature: "u"}, {Name: "parent", Signature: "i"}}},
			{Name: "ItemActivationRequested", Args: []dbus.Arg{{Name: "id", Signature: "i"}, {Name: "timestamp", Signature: "u"}}},
		},
		Properties: []dbus.Property{
			{Name: "Version", Signature: "u", Access: dbus.AccessRead, Get: func() (any, error) { return uint32(3), nil }},
			{Name: "TextDirection", Signature: "s", Access: dbus.AccessRead, Get: func() (any, error) { return "ltr", nil }},
			{Name: "Status", Signature: "s", Access: dbus.AccessRead, Get: func() (any, error) { return "normal", nil }},
			{Name: "IconThemePath", Signature: "as", Access: dbus.AccessRead, Get: func() (any, error) { return []string{}, nil }},
		},
	}
}
