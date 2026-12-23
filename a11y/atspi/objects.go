package atspi

import (
	"fmt"
	"math"
	"strings"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// errGone is the reply for a node the provider no longer has.
func errGone(id a11y.NodeID) error {
	return &dbus.Error{Name: dbus.ErrorNameUnknownObject, Text: fmt.Sprintf("node %d no longer exists", id)}
}

func badArg(format string, a ...any) error {
	return &dbus.Error{Name: dbus.ErrorNameInvalidArgs, Text: fmt.Sprintf(format, a...)}
}

// obj is what the Accessible and Component interfaces need of an object: the
// application, the frame and every node implement it with closures.
type obj struct {
	path     dbus.ObjectPath
	id       string
	nodeID   a11y.NodeID
	name     func() (string, error)
	desc     func() string
	role     func() (uint32, string)
	states   func() uint64
	parent   func() ref
	children func() []ref
	attrs    func() map[string]string
	ifaces   func() []string
	index    func() int32
	extents  func(coord uint32) [4]int32
	contains func(x, y int32, coord uint32) bool
	at       func(x, y int32, coord uint32) ref
	focus    func() bool
	// Set for nodes only.
	scroll    func() bool
	relations func() []dbus.Struct
	locale    func() string
}

var nullRef = ref{"", pathNull}

func refs(rs []ref) []dbus.Struct {
	out := make([]dbus.Struct, len(rs))
	for i, r := range rs {
		out[i] = r.wire()
	}
	return out
}

func a(sig string) dbus.Signature { return dbus.Signature(sig) }

func arg(name, sig string) dbus.Arg { return dbus.Arg{Name: name, Signature: a(sig)} }

// accessible builds org.a11y.atspi.Accessible for an object.
func (b *Bridge) accessible(o *obj) dbus.Interface {
	str := func(f func() (string, error)) func() (any, error) {
		return func() (any, error) { return f() }
	}
	return dbus.Interface{
		Name: ifAccessible,
		Properties: []dbus.Property{
			{Name: "Name", Signature: "s", Get: str(o.name)},
			{Name: "Description", Signature: "s", Get: func() (any, error) { return o.desc(), nil }},
			{Name: "Parent", Signature: "(so)", Get: func() (any, error) { return o.parent().wire(), nil }},
			{Name: "ChildCount", Signature: "i", Get: func() (any, error) { return int32(len(o.children())), nil }},
			{Name: "Locale", Signature: "s", Get: func() (any, error) {
				if o.locale != nil {
					return o.locale(), nil
				}
				return "", nil
			}},
			{Name: "AccessibleId", Signature: "s", Get: func() (any, error) { return o.id, nil }},
			{Name: "HelpText", Signature: "s", Get: func() (any, error) { return "", nil }},
		},
		Methods: []dbus.Method{
			{Name: "GetChildAtIndex", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "(so)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var i int32
					if err := c.Store(&i); err != nil {
						return nil, badArg("GetChildAtIndex: %v", err)
					}
					kids := o.children()
					if i < 0 || int(i) >= len(kids) {
						return nil, badArg("child index %d out of range 0..%d", i, len(kids))
					}
					return []any{kids[i].wire()}, nil
				}},
			{Name: "GetChildren", Out: []dbus.Arg{arg("", "a(so)")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{refs(o.children())}, nil
			}},
			{Name: "GetIndexInParent", Out: []dbus.Arg{arg("", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{o.index()}, nil
			}},
			{Name: "GetRelationSet", Out: []dbus.Arg{arg("", "a(ua(so))")}, Handler: func(*dbus.Message) ([]any, error) {
				if o.relations != nil {
					return []any{o.relations()}, nil
				}
				return []any{[]dbus.Struct{}}, nil
			}},
			{Name: "GetRole", Out: []dbus.Arg{arg("", "u")}, Handler: func(*dbus.Message) ([]any, error) {
				n, _ := o.role()
				return []any{n}, nil
			}},
			{Name: "GetRoleName", Out: []dbus.Arg{arg("", "s")}, Handler: func(*dbus.Message) ([]any, error) {
				_, s := o.role()
				return []any{s}, nil
			}},
			{Name: "GetLocalizedRoleName", Out: []dbus.Arg{arg("", "s")}, Handler: func(*dbus.Message) ([]any, error) {
				_, s := o.role()
				return []any{s}, nil
			}},
			{Name: "GetState", Out: []dbus.Arg{arg("", "au")}, Handler: func(*dbus.Message) ([]any, error) {
				s := o.states()
				if o.nodeID > 0 {
					b.mu.Lock()
					b.states[o.nodeID] = s
					b.mu.Unlock()
				}
				return []any{[]uint32{uint32(s), uint32(s >> 32)}}, nil
			}},
			{Name: "GetAttributes", Out: []dbus.Arg{arg("", "a{ss}")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{o.attrs()}, nil
			}},
			{Name: "GetApplication", Out: []dbus.Arg{arg("", "(so)")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{ref{b.conn.UniqueName(), pathRoot}.wire()}, nil
			}},
			{Name: "GetInterfaces", Out: []dbus.Arg{arg("", "as")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{o.ifaces()}, nil
			}},
		},
	}
}

// component builds org.a11y.atspi.Component. Coordinate types: 0 screen,
// 1 window, 2 parent (org.a11y.atspi.CoordType).
func (b *Bridge) component(o *obj) dbus.Interface {
	ext := func(c uint32) [4]int32 { return o.extents(c) }
	return dbus.Interface{
		Name: ifComponent,
		Methods: []dbus.Method{
			{Name: "Contains", In: []dbus.Arg{arg("x", "i"), arg("y", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var x, y int32
					var t uint32
					if err := c.Store(&x, &y, &t); err != nil {
						return nil, badArg("Contains: %v", err)
					}
					return []any{o.contains(x, y, t)}, nil
				}},
			{Name: "GetAccessibleAtPoint", In: []dbus.Arg{arg("x", "i"), arg("y", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "(so)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var x, y int32
					var t uint32
					if err := c.Store(&x, &y, &t); err != nil {
						return nil, badArg("GetAccessibleAtPoint: %v", err)
					}
					return []any{o.at(x, y, t).wire()}, nil
				}},
			{Name: "GetExtents", In: []dbus.Arg{arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "(iiii)")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var t uint32
					if err := c.Store(&t); err != nil {
						return nil, badArg("GetExtents: %v", err)
					}
					e := ext(t)
					return []any{dbus.Struct{e[0], e[1], e[2], e[3]}}, nil
				}},
			{Name: "GetPosition", In: []dbus.Arg{arg("coord_type", "u")}, Out: []dbus.Arg{arg("x", "i"), arg("y", "i")},
				Handler: func(c *dbus.Message) ([]any, error) {
					var t uint32
					if err := c.Store(&t); err != nil {
						return nil, badArg("GetPosition: %v", err)
					}
					e := ext(t)
					return []any{e[0], e[1]}, nil
				}},
			{Name: "GetSize", Out: []dbus.Arg{arg("w", "i"), arg("h", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				e := ext(1)
				return []any{e[2], e[3]}, nil
			}},
			{Name: "GetLayer", Out: []dbus.Arg{arg("", "u")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{uint32(3)}, nil // ATSPI_LAYER_WIDGET
			}},
			{Name: "GetMDIZOrder", Out: []dbus.Arg{arg("", "n")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{int16(0)}, nil
			}},
			{Name: "GrabFocus", Out: []dbus.Arg{arg("", "b")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{o.focus != nil && o.focus()}, nil
			}},
			{Name: "GetAlpha", Out: []dbus.Arg{arg("", "d")}, Handler: func(*dbus.Message) ([]any, error) {
				return []any{float64(1)}, nil
			}},
			{Name: "SetExtents", In: []dbus.Arg{arg("x", "i"), arg("y", "i"), arg("w", "i"), arg("h", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{false}, nil }},
			{Name: "SetPosition", In: []dbus.Arg{arg("x", "i"), arg("y", "i"), arg("coord_type", "u")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{false}, nil }},
			{Name: "SetSize", In: []dbus.Arg{arg("w", "i"), arg("h", "i")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{false}, nil }},
			{Name: "ScrollTo", In: []dbus.Arg{arg("type", "u")}, Out: []dbus.Arg{arg("", "b")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{o.scroll != nil && o.scroll()}, nil }},
		},
	}
}

func (b *Bridge) origin() (float64, float64) {
	if b.o.origin != nil {
		return b.o.origin()
	}
	if g := b.geom.Load(); g != nil {
		return g[0], g[1]
	}
	return 0, 0
}

func rect32(r a11y.Rect, dx, dy float64) [4]int32 {
	return [4]int32{clamp32(math.Floor(r.X + dx)), clamp32(math.Floor(r.Y + dy)), clamp32(math.Ceil(r.Width)), clamp32(math.Ceil(r.Height))}
}

func clamp32(f float64) int32 {
	switch {
	case f != f:
		return 0
	case f > math.MaxInt32:
		return math.MaxInt32
	case f < math.MinInt32:
		return math.MinInt32
	}
	return int32(f)
}

// exportFixed exports the application and the frame, the two objects above the
// provider's root.
func (b *Bridge) exportFixed() error {
	app := &obj{
		path: pathRoot, id: "root",
		name:   func() (string, error) { return b.o.appName, nil },
		desc:   func() string { return "" },
		role:   func() (uint32, string) { return roleApplication, "application" },
		states: func() uint64 { return bit(stEnabled) | bit(stSensitive) | bit(stShowing) | bit(stVisible) },
		parent: func() ref {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.embedded {
				return b.parent
			}
			return nullRef
		},
		children: func() []ref { return []ref{{b.conn.UniqueName(), pathFrame}} },
		attrs:    func() map[string]string { return map[string]string{"toolkit": "oneplatform"} },
		ifaces:   func() []string { return []string{ifAccessible, ifApplicaton, ifSocket} },
		index:    func() int32 { return -1 },
	}
	frame := &obj{
		path: pathFrame, id: "frame",
		name: func() (string, error) { return b.o.title, nil },
		desc: func() string { return "" },
		role: func() (uint32, string) { return roleFrame, "frame" },
		states: func() uint64 {
			s := bit(stEnabled) | bit(stSensitive) | bit(stShowing) | bit(stVisible) | bit(stResizable) | bit(stFocusable)
			if !b.inactive.Load() {
				s |= bit(stActive)
			}
			return s
		},
		parent:   func() ref { return ref{b.conn.UniqueName(), pathRoot} },
		children: func() []ref { return []ref{b.refOf(b.prov.Root())} },
		attrs:    func() map[string]string { return map[string]string{"toolkit": "oneplatform"} },
		ifaces:   func() []string { return []string{ifAccessible, ifComponent} },
		index:    func() int32 { return 0 },
	}
	win := func(c uint32) [4]int32 {
		x, y := b.windowOrigin(c)
		w, h := b.windowSize()
		return [4]int32{clamp32(x), clamp32(y), clamp32(w), clamp32(h)}
	}
	frame.extents = win
	frame.contains = func(x, y int32, c uint32) bool {
		e := win(c)
		return x >= e[0] && y >= e[1] && x < e[0]+e[2] && y < e[1]+e[3]
	}
	frame.at = func(x, y int32, c uint32) ref {
		ox, oy := b.windowOrigin(c)
		return b.refOf(b.prov.HitTest(float64(x)-ox, float64(y)-oy))
	}
	app.extents = func(uint32) [4]int32 { return [4]int32{} }
	_ = app.extents
	err := b.conn.Export(pathRoot, b.accessible(app), b.application(), b.socket())
	if err != nil {
		return err
	}
	return b.conn.Export(pathFrame, b.accessible(frame), b.component(frame))
}

// windowOrigin returns where the window content's origin is in the given
// coordinate space: the screen offset for the screen, 0 for window and parent.
func (b *Bridge) windowOrigin(coord uint32) (float64, float64) {
	if coord == 0 {
		return b.origin()
	}
	return 0, 0
}

func (b *Bridge) windowSize() (float64, float64) {
	if b.o.size != nil {
		return b.o.size()
	}
	if g := b.geom.Load(); g != nil {
		return g[2], g[3]
	}
	if n, ok := b.prov.Node(b.prov.Root()); ok {
		return n.Bounds.Width, n.Bounds.Height
	}
	return 0, 0
}

func (b *Bridge) application() dbus.Interface {
	return dbus.Interface{
		Name: ifApplicaton,
		Properties: []dbus.Property{
			{Name: "ToolkitName", Signature: "s", Get: func() (any, error) { return "oneplatform", nil }},
			{Name: "Version", Signature: "s", Get: func() (any, error) { return b.o.version, nil }},
			{Name: "AtspiVersion", Signature: "s", Get: func() (any, error) { return "2.1", nil }},
			{Name: "Id", Signature: "i", Access: dbus.AccessReadWrite, Get: func() (any, error) { return int32(0), nil },
				Set: func(dbus.Variant) error { return nil }},
		},
		Methods: []dbus.Method{
			{Name: "GetLocale", In: []dbus.Arg{arg("lctype", "u")}, Out: []dbus.Arg{arg("", "s")},
				Handler: func(*dbus.Message) ([]any, error) { return []any{""}, nil }},
		},
	}
}

func (b *Bridge) socket() dbus.Interface {
	return dbus.Interface{
		Name: ifSocket,
		Methods: []dbus.Method{
			{Name: "Embed", In: []dbus.Arg{arg("plug", "(so)")}, Out: []dbus.Arg{arg("", "(so)")},
				Handler: func(*dbus.Message) ([]any, error) {
					return nil, &dbus.Error{Name: "org.freedesktop.DBus.Error.NotSupported", Text: "this application does not embed other applications"}
				}},
			{Name: "Unembed", In: []dbus.Arg{arg("plug", "(so)")},
				Handler: func(*dbus.Message) ([]any, error) { return nil, nil }},
		},
	}
}

// export makes the accessible object of a node reachable. Exporting twice is
// a no-op.
func (b *Bridge) export(id a11y.NodeID) {
	b.mu.Lock()
	if _, ok := b.exported[id]; ok || b.closed {
		b.mu.Unlock()
		return
	}
	b.exported[id] = struct{}{}
	b.mu.Unlock()
	o := b.nodeObj(id)
	ifs := []dbus.Interface{b.accessible(o), b.component(o), b.actionIface(id), b.valueIface(id), b.textIface(id), b.editableIface(id), b.tableIface(id), b.cellIface(id), b.selectionIface(id), b.imageIface(id)}
	if err := b.conn.Export(nodePath(id), ifs...); err != nil {
		b.mu.Lock()
		delete(b.exported, id)
		b.mu.Unlock()
	}
}

// nodeObj builds the object view of a node. Every closure pulls the node from
// the provider, so answers are always current.
func (b *Bridge) nodeObj(id a11y.NodeID) *obj {
	get := func() (a11y.Node, bool) { return b.prov.Node(id) }
	o := &obj{path: nodePath(id), id: "n" + fmt.Sprint(int64(id)), nodeID: id}
	o.name = func() (string, error) {
		n, ok := get()
		if !ok {
			return "", errGone(id)
		}
		return n.Name, nil
	}
	o.desc = func() string { n, _ := get(); return n.Description }
	o.role = func() (uint32, string) {
		n, _ := get()
		if id == b.prov.Root() {
			return roleDocumentWeb, "document web" // the provider's root stands for the window's content
		}
		r := roleOf(&n)
		return r.num, r.name
	}
	o.states = func() uint64 {
		n, ok := get()
		if !ok {
			return bit(stDefunct)
		}
		return stateBits(&n, b.prov.Focused() == id)
	}
	o.parent = func() ref {
		n, _ := get()
		if id == b.prov.Root() || n.Parent <= 0 {
			return ref{b.conn.UniqueName(), pathFrame}
		}
		return b.refOf(n.Parent)
	}
	o.children = func() []ref {
		n, _ := get()
		out := make([]ref, 0, len(n.Children))
		ids := make([]a11y.NodeID, 0, len(n.Children))
		for _, c := range n.Children {
			if _, ok := b.prov.Node(c); ok {
				out = append(out, b.refOf(c))
				ids = append(ids, c)
			}
		}
		b.mu.Lock()
		b.kids[id] = ids
		b.mu.Unlock()
		return out
	}
	o.attrs = func() map[string]string {
		n, _ := get()
		r := roleOf(&n)
		m := map[string]string{"toolkit": "oneplatform", "xml-roles": r.aria, "id": o.id}
		if n.Level > 0 {
			m["level"] = fmt.Sprint(n.Level)
		}
		if n.Placeholder != "" {
			m["placeholder-text"] = n.Placeholder
		}
		if n.Live != a11y.LiveDefault {
			m["live"] = strings.ToLower(n.Live.String())
			m["container-live"] = m["live"]
		}
		if t := n.Table; t != nil {
			// Counted from 1, as ARIA's aria-rowindex and its siblings are.
			for name, v := range map[string]int{"rowcount": t.RowCount, "colcount": t.ColumnCount, "rowindex": t.RowIndex + 1, "colindex": t.ColumnIndex + 1} {
				if v > 0 {
					m[name] = fmt.Sprint(v)
				}
			}
		}
		objectAttributes(&n, m)
		for k, v := range n.Attributes {
			m[k] = v
		}
		return m
	}
	o.ifaces = func() []string {
		n, _ := get()
		return nodeInterfaces(&n)
	}
	o.index = func() int32 {
		n, _ := get()
		if id == b.prov.Root() {
			return 0
		}
		if p, ok := b.prov.Node(n.Parent); ok {
			for i, c := range p.Children {
				if c == id {
					return int32(i)
				}
			}
		}
		return -1
	}
	o.extents = func(coord uint32) [4]int32 {
		n, _ := get()
		dx, dy := b.windowOrigin(coord)
		if coord == 2 {
			if p, ok := b.prov.Node(n.Parent); ok {
				dx, dy = -p.Bounds.X, -p.Bounds.Y
			}
		}
		return rect32(n.Bounds, dx, dy)
	}
	o.contains = func(x, y int32, coord uint32) bool {
		n, _ := get()
		dx, dy := b.windowOrigin(coord)
		return n.Bounds.Contains(float64(x)-dx, float64(y)-dy)
	}
	o.at = func(x, y int32, coord uint32) ref {
		dx, dy := b.windowOrigin(coord)
		hit := b.prov.HitTest(float64(x)-dx, float64(y)-dy)
		if hit == 0 {
			return nullRef
		}
		return b.refOf(hit)
	}
	o.focus = func() bool { return b.prov.Perform(id, a11y.ActionFocus, a11y.ActionArgs{}) }
	o.scroll = func() bool {
		n, ok := get()
		return ok && n.HasAction(a11y.ActionScrollIntoView) && b.prov.Perform(id, a11y.ActionScrollIntoView, a11y.ActionArgs{})
	}
	o.relations = func() []dbus.Struct { return b.relationSet(id) }
	o.locale = func() string { n, _ := get(); return locale(n.Language) }
	return o
}

// nodeInterfaces lists the AT-SPI2 interfaces a node implements.
func nodeInterfaces(n *a11y.Node) []string {
	l := []string{ifAccessible, ifComponent}
	if len(atspiActions(n)) > 0 {
		l = append(l, ifAction)
	}
	if n.HasRange() {
		l = append(l, ifValue)
	}
	if hasText(n) {
		l = append(l, ifText)
		if isEditable(n) {
			l = append(l, ifEditable)
		}
	}
	if n.Role == a11y.RoleTable {
		l = append(l, ifTable)
	}
	if a11ytree.IsCell(n.Role) {
		l = append(l, ifTableCell)
	}
	if a11ytree.IsSelectionContainer(n.Role) && n.Role != a11y.RoleTable {
		l = append(l, ifSelection)
	}
	if n.Role == a11y.RoleImage {
		l = append(l, ifImage)
	}
	return l
}

func hasText(n *a11y.Node) bool { return n.Text != "" || isTextRole(n.Role) }

func isEditable(n *a11y.Node) bool {
	return isTextRole(n.Role) && !n.States.Has(a11y.StateReadOnly) && !n.States.Has(a11y.StateDisabled)
}

// atspiActions returns the actions of the Action interface, in the node's
// order. SetValue and SetSelection reach screen readers through the Value and
// Text interfaces instead.
func atspiActions(n *a11y.Node) []a11y.Action {
	var out []a11y.Action
	for _, x := range n.Actions {
		switch x {
		case a11y.ActionPress, a11y.ActionFocus, a11y.ActionIncrement, a11y.ActionDecrement, a11y.ActionExpand, a11y.ActionCollapse:
			out = append(out, x)
		}
	}
	return out
}

func actionName(x a11y.Action) string {
	switch x {
	case a11y.ActionPress:
		return "click"
	case a11y.ActionFocus:
		return "setFocus"
	case a11y.ActionIncrement:
		return "increment"
	case a11y.ActionDecrement:
		return "decrement"
	case a11y.ActionExpand:
		return "expand"
	case a11y.ActionCollapse:
		return "collapse"
	}
	return strings.ToLower(x.String())
}

func (b *Bridge) actionIface(id a11y.NodeID) dbus.Interface {
	acts := func() ([]a11y.Action, error) {
		n, ok := b.prov.Node(id)
		if !ok {
			return nil, errGone(id)
		}
		return atspiActions(&n), nil
	}
	pick := func(c *dbus.Message) (a11y.Action, error) {
		var i int32
		if err := c.Store(&i); err != nil {
			return 0, badArg("%s: %v", c.Member, err)
		}
		l, err := acts()
		if err != nil {
			return 0, err
		}
		if i < 0 || int(i) >= len(l) {
			return 0, badArg("action index %d out of range 0..%d", i, len(l))
		}
		return l[i], nil
	}
	return dbus.Interface{
		Name: ifAction,
		Properties: []dbus.Property{{Name: "NActions", Signature: "i", Get: func() (any, error) {
			l, err := acts()
			return int32(len(l)), err
		}}},
		Methods: []dbus.Method{
			{Name: "GetName", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "s")}, Handler: func(c *dbus.Message) ([]any, error) {
				x, err := pick(c)
				return []any{actionName(x)}, err
			}},
			{Name: "GetLocalizedName", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "s")}, Handler: func(c *dbus.Message) ([]any, error) {
				x, err := pick(c)
				return []any{actionName(x)}, err
			}},
			{Name: "GetDescription", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "s")}, Handler: func(c *dbus.Message) ([]any, error) {
				_, err := pick(c)
				return []any{""}, err
			}},
			{Name: "GetKeyBinding", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "s")}, Handler: func(c *dbus.Message) ([]any, error) {
				x, err := pick(c)
				n, _ := b.prov.Node(id)
				if x != a11y.ActionPress && x != a11y.ActionFocus {
					n.Shortcut = ""
				}
				return []any{n.Shortcut}, err
			}},
			{Name: "GetActions", Out: []dbus.Arg{arg("", "a(sss)")}, Handler: func(*dbus.Message) ([]any, error) {
				l, err := acts()
				out := make([]dbus.Struct, len(l))
				for i, x := range l {
					out[i] = dbus.Struct{actionName(x), "", ""}
				}
				return []any{out}, err
			}},
			{Name: "DoAction", In: []dbus.Arg{arg("index", "i")}, Out: []dbus.Arg{arg("", "b")}, Handler: func(c *dbus.Message) ([]any, error) {
				x, err := pick(c)
				if err != nil {
					return nil, err
				}
				return []any{b.prov.Perform(id, x, a11y.ActionArgs{})}, nil
			}},
		},
	}
}

func (b *Bridge) valueIface(id a11y.NodeID) dbus.Interface {
	f := func(pick func(*a11y.Node) float64) func() (any, error) {
		return func() (any, error) {
			n, ok := b.prov.Node(id)
			if !ok || !n.HasRange() {
				return nil, errGone(id)
			}
			return pick(&n), nil
		}
	}
	return dbus.Interface{
		Name: ifValue,
		Properties: []dbus.Property{
			{Name: "MinimumValue", Signature: "d", Get: f(func(n *a11y.Node) float64 { return span(n).Min })},
			{Name: "MaximumValue", Signature: "d", Get: f(func(n *a11y.Node) float64 { return span(n).Max })},
			{Name: "MinimumIncrement", Signature: "d", Get: f(func(n *a11y.Node) float64 { return (span(n).Max - span(n).Min) / 100 })},
			{Name: "CurrentValue", Signature: "d", Access: dbus.AccessReadWrite, Get: f(func(n *a11y.Node) float64 { return span(n).Value }),
				Set: func(v dbus.Variant) error {
					x, ok := v.Value.(float64)
					if !ok || math.IsNaN(x) || math.IsInf(x, 0) {
						return badArg("CurrentValue is a finite double")
					}
					if !b.prov.Perform(id, a11y.ActionSetValue, a11y.ActionArgs{Number: x, HasNumber: true}) {
						return &dbus.Error{Name: dbus.ErrorNameFailed, Text: "the application refused the value"}
					}
					return nil
				}},
			{Name: "Text", Signature: "s", Get: func() (any, error) {
				n, ok := b.prov.Node(id)
				if !ok {
					return nil, errGone(id)
				}
				return n.Value, nil
			}},
		},
	}
}

// span is the node's range, zero for none.
func span(n *a11y.Node) a11y.Range {
	if n.Range == nil {
		return a11y.Range{}
	}
	return *n.Range
}
