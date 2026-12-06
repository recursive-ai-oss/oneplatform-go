package shell

import (
	"strings"
	"sync"
	"unicode"

	"recursiveai.org/go/oneplatform/dbus"
)

// MenuKind says how a [MenuItem] behaves.
type MenuKind uint8

// Menu item kinds.
const (
	// MenuNormal is an item that can be clicked. It is the zero value.
	MenuNormal MenuKind = iota
	// MenuCheck is an item with a check mark, shown when Checked.
	MenuCheck
	// MenuSeparator is a dividing line; its other fields are ignored.
	MenuSeparator
)

// MenuItem is one entry of a tray menu. An item with Children opens a
// submenu and is not itself clickable.
type MenuItem struct {
	// ID is reported in [TrayEvent.ItemID] when the item is clicked. Items
	// that keep their ID across [Tray.SetMenu] calls keep their identity at
	// the tray host. Empty for separators.
	ID string
	// Label is the item's text. A literal underscore is fine: the menu
	// protocol's mnemonic marker is escaped for you.
	Label string
	// Icon is a themed icon name shown beside the label.
	Icon string
	// Shortcut is the key combination shown beside the label as a hint, for
	// example "Ctrl+Shift+S". It is display only; the tray host does not
	// trigger the item with it. Text that is not a modifier list and a key
	// is ignored.
	Shortcut string
	// Kind is the item's behaviour; the zero value is [MenuNormal].
	Kind MenuKind
	// Checked is the state of a [MenuCheck] item. The tray does not toggle
	// it on a click: the program decides and calls [Tray.SetMenu].
	Checked bool
	// Disabled greys the item out and stops clicks.
	Disabled bool
	// Hidden leaves the item out of the displayed menu.
	Hidden bool
	// Children are the items of a submenu.
	Children []MenuItem
}

// menuNode is the live form of an item: the integer id the dbusmenu protocol
// addresses it by, and its children.
type menuNode struct {
	id       int32
	item     MenuItem
	children []*menuNode
}

// dbusMenu is the state behind the com.canonical.dbusmenu interface.
type dbusMenu struct {
	mu      sync.Mutex
	rev     uint32
	root    *menuNode
	byID    map[int32]*menuNode
	ids     map[string]int32 // user id to protocol id, stable across replacements
	next    int32
	onClick func(id string)
}

func newDBusMenu(items []MenuItem, onClick func(string)) *dbusMenu {
	m := &dbusMenu{onClick: onClick, ids: map[string]int32{}, next: 1}
	m.set(items)
	return m
}

// set replaces the whole tree and bumps the revision.
func (m *dbusMenu) set(items []MenuItem) uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	byID := map[int32]*menuNode{}
	used := map[int32]bool{0: true}
	var build func(items []MenuItem) []*menuNode
	build = func(items []MenuItem) []*menuNode {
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
	byID[0] = root
	m.root, m.byID = root, byID
	m.rev++
	return m.rev
}

// escapeLabel doubles underscores: in a dbusmenu label a single underscore
// marks the mnemonic (com.canonical.dbusmenu, "label").
func escapeLabel(s string) string { return strings.ReplaceAll(s, "_", "__") }

// props builds the property dictionary of a node; names limits it (empty
// means all).
func (n *menuNode) props(names []string) map[string]dbus.Variant {
	all := map[string]dbus.Variant{}
	if n.id == 0 {
		all["children-display"] = sv("submenu")
		return pick(all, names)
	}
	it := n.item
	if it.Kind == MenuSeparator {
		all["type"] = sv("separator")
		if it.Hidden {
			all["visible"] = bv(false)
		}
		return pick(all, names)
	}
	all["label"] = sv(escapeLabel(it.Label))
	if it.Disabled {
		all["enabled"] = bv(false)
	}
	if it.Hidden {
		all["visible"] = bv(false)
	}
	if it.Icon != "" {
		all["icon-name"] = sv(it.Icon)
	}
	if it.Kind == MenuCheck {
		all["toggle-type"] = sv("checkmark")
		state := int32(0)
		if it.Checked {
			state = 1
		}
		all["toggle-state"] = dbus.Variant{Sig: "i", Value: state}
	}
	if len(it.Children) > 0 {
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
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 128 {
		return nil
	}
	var parts []string
	key := ""
	switch {
	case s == "+":
		key = "plus"
	case strings.HasSuffix(s, "++"):
		key = "plus"
		parts = strings.Split(strings.TrimSuffix(s, "++"), "+")
	default:
		parts = strings.Split(s, "+")
		key = strings.TrimSpace(parts[len(parts)-1])
		parts = parts[:len(parts)-1]
	}
	if key == "" {
		return nil
	}
	var out []string
	for _, p := range parts {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			out = append(out, "Control")
		case "alt":
			out = append(out, "Alt")
		case "shift":
			out = append(out, "Shift")
		case "super", "meta", "win", "logo", "cmd":
			out = append(out, "Super")
		default:
			return nil
		}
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
func (m *dbusMenu) layout(parent, depth int32, names []string) (rev uint32, node layoutNode, ok bool) {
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
func (m *dbusMenu) groupProps(ids []int32, names []string) []groupItem {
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
func (m *dbusMenu) event(id int32, kind string) bool {
	m.mu.Lock()
	n, ok := m.byID[id]
	var user string
	click := false
	if ok && kind == "clicked" && n.id != 0 {
		it := n.item
		if it.Kind != MenuSeparator && !it.Disabled && len(n.children) == 0 {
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
