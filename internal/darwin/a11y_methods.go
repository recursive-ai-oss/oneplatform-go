//go:build darwin && !ios && (amd64 || arm64)

package darwin

// The methods of the NSAccessibility protocol that the content view and the
// elements answer (NSAccessibilityProtocols.h). Both classes share them.

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
	"recursiveai.org/go/oneplatform/internal/nsaccess"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// maxValueText bounds the text a client may set, in bytes.
const maxValueText = 1 << 20

// Selectors isAccessibilitySelectorAllowed: decides about. Those we do not
// implement are refused so that no element advertises them.
var (
	ruledSelectors = []string{
		"accessibilityPerformPress", "accessibilityPerformIncrement", "accessibilityPerformDecrement",
		"setAccessibilityValue:", "setAccessibilityFocused:", "setAccessibilityExpanded:", "setAccessibilityDisclosed:",
		"setAccessibilitySelectedTextRange:", "isAccessibilityExpanded", "isAccessibilityDisclosed",
		"accessibilityDisclosureLevel", "isAccessibilitySelected", "accessibilityMinValue", "accessibilityMaxValue",
		"accessibilityValueDescription", "accessibilityNumberOfCharacters", "accessibilitySelectedText",
		"accessibilitySelectedTextRange", "accessibilitySelectedTextRanges", "accessibilityVisibleCharacterRange",
		"accessibilityInsertionPointLineNumber", "accessibilityStringForRange:", "accessibilityLineForIndex:",
		"accessibilityRangeForLine:", "accessibilityRangeForIndex:", "accessibilityFrameForRange:",
		"accessibilityRows", "accessibilityVisibleRows", "accessibilitySelectedRows", "accessibilityColumns",
		"accessibilityRowCount", "accessibilityColumnCount", "accessibilityIndex", "accessibilityRowIndexRange",
		"accessibilityColumnIndexRange", "accessibilitySelectedChildren", "accessibilityTabs", "accessibilityOrientation",
		"accessibilityPlaceholderValue", "accessibilityTitleUIElement", "accessibilityLinkedUIElements",
		"setAccessibilitySelectedChildren:", "setAccessibilitySelectedRows:",
	}
	refusedSelectors = []string{
		"accessibilityPerformConfirm", "accessibilityPerformCancel", "accessibilityPerformShowMenu",
		"accessibilityPerformPick", "accessibilityPerformRaise", "accessibilityPerformDelete",
		"accessibilityPerformShowAlternateUI", "accessibilityPerformShowDefaultUI",
	}
	selectorNames map[uintptr]string // main thread only
)

// selectorAllowed answers whether a client may use a method on the target.
func selectorAllowed(t target, sel uintptr) bool {
	if selectorNames == nil {
		selectorNames = map[uintptr]string{}
		for _, list := range [][]string{ruledSelectors, refusedSelectors} {
			for _, s := range list {
				selectorNames[ns.Sel(s)] = s
			}
		}
	}
	name, ok := selectorNames[sel]
	if !ok {
		return true
	}
	for _, s := range refusedSelectors {
		if s == name {
			return false
		}
	}
	if t.col >= 0 {
		// A column has only its place in the table and its cells.
		return name == "accessibilityIndex"
	}
	return nsaccess.Allows(&t.node, name)
}

// ax makes a method that answers about a node. On the view with no bridge the
// result stays zero.
func ax(sel, types string, fn func(t target, c *ns.Call)) ns.Method {
	return ns.Method{Sel: sel, Types: types, Do: func(c *ns.Call) {
		if t, ok := resolve(c.Self); ok {
			fn(t, c)
		}
	}}
}

func axString(sel string, fn func(t target) string) ns.Method {
	return ax(sel, "@@:", func(t target, c *ns.Call) {
		if s := fn(t); s != "" {
			c.Return(ns.String(s))
		}
	})
}

func axBool(sel string, fn func(t target) bool) ns.Method {
	return ax(sel, "B@:", func(t target, c *ns.Call) { c.ReturnBool(fn(t)) })
}

func axInt(sel string, fn func(t target) int) ns.Method {
	return ax(sel, "q@:", func(t target, c *ns.Call) { c.Return(uintptr(fn(t))) })
}

func axRange(sel string, fn func(t target) (int, int)) ns.Method {
	return ax(sel, encRange+"@:", func(t target, c *ns.Call) {
		loc, n := fn(t)
		c.ReturnRange(ns.Range{Location: uintptr(loc), Length: uintptr(n)})
	})
}

func axArray(sel, attr string) ns.Method {
	return ax(sel, "@@:", func(t target, c *ns.Call) {
		c.Return(t.br.objects(t.list(attr), 0, maxArray))
	})
}

func number(v float64) ns.ID {
	return ns.SendF(ns.Class("NSNumber"), "numberWithDouble:", nil, v)
}

func integerNumber(v int) ns.ID {
	return ns.Send(ns.Class("NSNumber"), "numberWithInteger:", uintptr(v))
}

func axNumber(sel string, fn func(t target) float64) ns.Method {
	return ax(sel, "@@:", func(t target, c *ns.Call) {
		if v := fn(t); t.node.HasRange() && !math.IsNaN(v) && !math.IsInf(v, 0) {
			c.Return(number(v))
		}
	})
}

func axPerform(sel string, a a11y.Action) ns.Method {
	return ax(sel, "B@:", func(t target, c *ns.Call) { c.ReturnBool(t.perform(a, a11y.ActionArgs{})) })
}

func axExpand(sel string) ns.Method {
	return ax(sel, "v@:B", func(t target, c *ns.Call) {
		a := a11y.ActionCollapse
		if c.Int(0)&0xff != 0 {
			a = a11y.ActionExpand
		}
		t.perform(a, a11y.ActionArgs{})
	})
}

// setValue hands a value set by a client to the program.
func setValue(t target, obj ns.ID) {
	if obj == 0 {
		return
	}
	var args a11y.ActionArgs
	switch {
	case ns.Bool(obj, "isKindOfClass:", ns.Class("NSNumber")):
		v := ns.Float(obj, "doubleValue")
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		if nsaccess.IsText(&t.node) {
			args.Text = strconv.FormatFloat(v, 'f', -1, 64)
		} else {
			args.Number, args.HasNumber = v, true
		}
	case ns.Bool(obj, "isKindOfClass:", ns.Class("NSString")), ns.Bool(obj, "isKindOfClass:", ns.Class("NSAttributedString")):
		if ns.Bool(obj, "isKindOfClass:", ns.Class("NSAttributedString")) {
			obj = ns.Send(obj, "string")
		}
		s, err := ns.GoString(obj, maxValueText)
		if err != nil {
			return
		}
		args.Text = s
		if t.node.HasRange() {
			v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return
			}
			args = a11y.ActionArgs{Number: v, HasNumber: true}
		}
	default:
		return
	}
	if args.HasNumber && span(&t.node).Min < span(&t.node).Max {
		args.Number = min(max(args.Number, span(&t.node).Min), span(&t.node).Max)
	}
	t.perform(a11y.ActionSetValue, args)
}

func (t target) selection() (int, int) {
	return nsaccess.SelectionRange(nsaccess.Text(&t.node), t.node.SelectionStart, t.node.SelectionEnd)
}

// parentObject is the object above the target.
func (t target) parentObject() ns.ID {
	if t.col >= 0 {
		return t.br.object(t.id)
	}
	if o := t.br.object(t.node.Parent); o != 0 && t.node.Parent != t.id {
		return o
	}
	return t.br.w.view
}

// sharedAccessibilityMethods are answered by the view and the elements alike.
func sharedAccessibilityMethods() []ns.Method {
	return []ns.Method{
		axString("accessibilityRole", func(t target) string { return t.role().Role }),
		axString("accessibilitySubrole", func(t target) string { return t.role().Sub }),
		ax("accessibilityRoleDescription", "@@:", func(t target, c *ns.Call) {
			if t.col < 0 && t.node.RoleDescription != "" {
				c.Return(ns.String(t.node.RoleDescription))
				return
			}
			r := t.role()
			var sub ns.ID
			if r.Sub != "" {
				sub = ns.String(r.Sub)
			}
			c.Return(ns.AccessibilityRoleDescription(ns.String(r.Role), sub))
		}),
		axString("accessibilityLabel", func(t target) string {
			if t.col >= 0 {
				return ""
			}
			return nsaccess.Label(&t.node)
		}),
		axString("accessibilityHelp", func(t target) string { return t.node.Description }),
		axString("accessibilityIdentifier", target.identifier),
		ax("accessibilityValue", "@@:", func(t target, c *ns.Call) {
			if t.col >= 0 {
				return
			}
			switch v := nsaccess.ValueOf(&t.node); v.Kind {
			case nsaccess.Integer:
				c.Return(integerNumber(int(v.Num)))
			case nsaccess.Number:
				c.Return(number(v.Num))
			case nsaccess.String:
				c.Return(ns.String(v.Str))
			}
		}),
		ax("setAccessibilityValue:", "v@:@", func(t target, c *ns.Call) { setValue(t, c.Int(0)) }),
		axString("accessibilityValueDescription", func(t target) string { return t.node.Value }),
		axNumber("accessibilityMinValue", func(t target) float64 { return span(&t.node).Min }),
		axNumber("accessibilityMaxValue", func(t target) float64 { return span(&t.node).Max }),
		ax("accessibilityChildren", "@@:", func(t target, c *ns.Call) {
			c.Return(t.br.objects(t.list("AXChildren"), 0, maxArray))
		}),
		// Long arrays are read a range at a time, so that only the elements a
		// client asks for are made.
		ax("accessibilityArrayAttributeCount:", "Q@:@", func(t target, c *ns.Call) {
			attr, err := ns.GoString(c.Int(0), 256)
			if err != nil {
				return
			}
			if attr == "AXColumns" {
				c.Return(uintptr(len(t.columns())))
				return
			}
			c.Return(uintptr(len(t.list(attr))))
		}),
		ax("accessibilityArrayAttributeValues:index:maxCount:", "@@:@QQ", func(t target, c *ns.Call) {
			attr, err := ns.GoString(c.Int(0), 256)
			if err != nil {
				return
			}
			index, count := uint(c.Int(1)), uint(c.Int(2))
			if attr == "AXColumns" {
				all := t.columns()
				all = all[min(index, uint(len(all))):]
				c.Return(ns.Array(all[:min(count, uint(len(all)))]...))
				return
			}
			c.Return(t.br.objects(t.list(attr), index, count))
		}),
		ax("accessibilityFocusedUIElement", "@@:", func(t target, c *ns.Call) {
			if o := t.br.object(t.br.p.Focused()); o != 0 {
				c.Return(o)
				return
			}
			c.Return(c.Self)
		}),
		ax("accessibilityHitTest:", "@@:"+encPoint, func(t target, c *ns.Call) {
			c.Return(t.br.hit(c.Float(0), c.Float(1)))
		}),
		ax("isAccessibilitySelectorAllowed:", "B@::", func(t target, c *ns.Call) {
			c.ReturnBool(selectorAllowed(t, c.Int(0)))
		}),

		axBool("isAccessibilityEnabled", func(t target) bool { return !t.node.States.Has(a11y.StateDisabled) }),
		axBool("isAccessibilityFocused", func(t target) bool { return t.col < 0 && t.br.p.Focused() == t.id }),
		ax("setAccessibilityFocused:", "v@:B", func(t target, c *ns.Call) {
			if c.Int(0)&0xff != 0 {
				t.perform(a11y.ActionFocus, a11y.ActionArgs{})
			}
		}),
		axBool("isAccessibilitySelected", func(t target) bool { return t.node.States.Has(a11y.StateSelected) }),
		axBool("isAccessibilityExpanded", func(t target) bool { return t.node.States.Has(a11y.StateExpanded) }),
		axExpand("setAccessibilityExpanded:"),
		axBool("isAccessibilityDisclosed", func(t target) bool { return t.node.States.Has(a11y.StateExpanded) }),
		axExpand("setAccessibilityDisclosed:"),
		axInt("accessibilityDisclosureLevel", func(t target) int { return max(t.node.Level-1, 0) }),
		axBool("isAccessibilityRequired", func(t target) bool { return t.node.States.Has(a11y.StateRequired) }),
		axBool("isAccessibilityModal", func(t target) bool { return t.node.States.Has(a11y.StateModal) }),
		axBool("isAccessibilityProtectedContent", func(t target) bool { return t.node.States.Has(a11y.StatePassword) }),
		axInt("accessibilityOrientation", func(t target) int {
			return nsaccess.Orientation(&t.node)
		}),

		axInt("accessibilityNumberOfCharacters", func(t target) int { return nsaccess.Units(nsaccess.Text(&t.node)) }),
		axString("accessibilitySelectedText", func(t target) string {
			loc, n := t.selection()
			return nsaccess.Substring(nsaccess.Text(&t.node), uint(loc), uint(n))
		}),
		axRange("accessibilitySelectedTextRange", target.selection),
		ax("setAccessibilitySelectedTextRange:", "v@:"+encRange, func(t target, c *ns.Call) {
			start, end := nsaccess.Selection(nsaccess.Text(&t.node), uint(c.Int(0)), uint(c.Int(1)))
			t.perform(a11y.ActionSetSelection, a11y.ActionArgs{Start: start, End: end})
		}),
		ax("accessibilitySelectedTextRanges", "@@:", func(t target, c *ns.Call) {
			loc, n := t.selection()
			v := ns.Send(ns.Class("NSValue"), "valueWithRange:", uintptr(loc), uintptr(n))
			c.Return(ns.Array(v))
		}),
		axRange("accessibilityVisibleCharacterRange", func(t target) (int, int) {
			return 0, nsaccess.Units(nsaccess.Text(&t.node))
		}),
		axInt("accessibilityInsertionPointLineNumber", func(t target) int {
			loc, _ := t.selection()
			return nsaccess.LineForIndex(nsaccess.Text(&t.node), uint(loc), a11ytree.LineStarts(&t.node)...)
		}),
		ax("accessibilityStringForRange:", "@@:"+encRange, func(t target, c *ns.Call) {
			c.Return(ns.String(nsaccess.Substring(nsaccess.Text(&t.node), uint(c.Int(0)), uint(c.Int(1)))))
		}),
		ax("accessibilityLineForIndex:", "q@:q", func(t target, c *ns.Call) {
			c.Return(uintptr(nsaccess.LineForIndex(nsaccess.Text(&t.node), uint(c.Int(0)), a11ytree.LineStarts(&t.node)...)))
		}),
		ax("accessibilityRangeForLine:", encRange+"@:q", func(t target, c *ns.Call) {
			loc, n := nsaccess.RangeForLine(nsaccess.Text(&t.node), int(c.Int(0)), a11ytree.LineStarts(&t.node)...)
			c.ReturnRange(ns.Range{Location: uintptr(loc), Length: uintptr(n)})
		}),
		ax("accessibilityRangeForIndex:", encRange+"@:q", func(t target, c *ns.Call) {
			loc, n := nsaccess.RangeForIndex(nsaccess.Text(&t.node), uint(c.Int(0)))
			c.ReturnRange(ns.Range{Location: uintptr(loc), Length: uintptr(n)})
		}),
		// A range has the rectangle of its characters where the node says where
		// they are, else the node's.
		ax("accessibilityFrameForRange:", encRect+"@:"+encRange, func(t target, c *ns.Call) {
			start, end := nsaccess.Selection(nsaccess.Text(&t.node), uint(c.Int(0)), uint(c.Int(1)))
			r := t.node.Bounds
			if rects := a11ytree.RangeRects(&t.node, start, end); len(rects) > 0 {
				r = rects[0]
				for _, o := range rects[1:] {
					x, y := min(r.X, o.X), min(r.Y, o.Y)
					r = a11y.Rect{X: x, Y: y, Width: max(r.X+r.Width, o.X+o.Width) - x, Height: max(r.Y+r.Height, o.Y+o.Height) - y}
				}
			}
			c.ReturnRect(t.br.frame(r))
		}),

		axString("accessibilityPlaceholderValue", func(t target) string { return t.node.Placeholder }),
		ax("accessibilityTitleUIElement", "@@:", func(t target, c *ns.Call) {
			if l := a11ytree.Targets(&t.node, a11y.RelationLabelledBy); len(l) > 0 {
				c.Return(t.br.object(l[0]))
			}
		}),
		ax("accessibilityLinkedUIElements", "@@:", func(t target, c *ns.Call) {
			c.Return(t.br.objects(nsaccess.Linked(&t.node), 0, maxArray))
		}),
		axArray("accessibilityRows", "AXRows"),
		axArray("accessibilityVisibleRows", "AXVisibleRows"),
		axArray("accessibilitySelectedRows", "AXSelectedRows"),
		axArray("accessibilitySelectedChildren", "AXSelectedChildren"),
		axArray("accessibilityTabs", "AXTabs"),
		ax("accessibilityColumns", "@@:", func(t target, c *ns.Call) { c.Return(ns.Array(t.columns()...)) }),
		axInt("accessibilityRowCount", func(t target) int { return len(t.br.rows(&t.node, maxRows)) }),
		axInt("accessibilityColumnCount", func(t target) int { return t.br.columnCount(&t.node) }),
		axInt("accessibilityIndex", func(t target) int {
			if t.col >= 0 {
				return t.col
			}
			i, _ := t.br.rowIndex(t.node)
			return i
		}),
		axRange("accessibilityRowIndexRange", func(t target) (int, int) {
			c := t.br.cell(t.id)
			return c.Row, c.RowSpan
		}),
		axRange("accessibilityColumnIndexRange", func(t target) (int, int) {
			c := t.br.cell(t.id)
			return c.Col, c.ColSpan
		}),
	}
}

// accessibilityViewMethods are the view's. With no provider attached they
// answer what a plain view does: it is not an element of its own.
func accessibilityViewMethods() []ns.Method {
	ms := sharedAccessibilityMethods()
	for i := range ms {
		fn := ms[i].Do
		var plain func(c *ns.Call)
		switch ms[i].Sel {
		case "accessibilityRole":
			plain = func(c *ns.Call) { c.Return(ns.String("AXUnknown")) }
		case "accessibilityFocusedUIElement", "accessibilityHitTest:":
			plain = func(c *ns.Call) { c.Return(c.Self) }
		case "isAccessibilityEnabled":
			plain = func(c *ns.Call) { c.ReturnBool(true) }
		case "isAccessibilitySelectorAllowed:":
			// The view has the perform methods of every node; without a tree it
			// offers none of them.
			plain = func(c *ns.Call) {
				sel := c.Int(0)
				c.ReturnBool(sel != ns.Sel("accessibilityPerformPress") &&
					sel != ns.Sel("accessibilityPerformIncrement") && sel != ns.Sel("accessibilityPerformDecrement"))
			}
		case "accessibilityChildren", "accessibilityArrayAttributeValues:index:maxCount:":
			plain = func(c *ns.Call) { c.Return(ns.Array()) }
		default:
			continue
		}
		ms[i].Do = func(c *ns.Call) {
			if w := owners[c.Self]; w == nil || w.a11y == nil {
				plain(c)
				return
			}
			fn(c)
		}
	}
	ms = append(append(ms, pressMethods()...), adjustMethods()...)
	ms = append(append(ms, selectionMethods()...), informalMethods("NSView")...)
	ms = append(ms, actionByName())
	return append(ms, axBool("isAccessibilityElement", func(target) bool { return true }))
}

// actionByName answers accessibilityPerformAction: of the older informal
// protocol (NSAccessibility). AppKit's own accessibilityPerformPress and its
// siblings, on a class that does not override them, send it, and an element
// without it raises an exception that ends the program. perform runs only what
// the node lists.
func actionByName() ns.Method {
	return ax("accessibilityPerformAction:", "v@:@", func(t target, c *ns.Call) {
		name, err := ns.GoString(c.Int(0), 256)
		if err != nil {
			return
		}
		switch name {
		case "AXPress":
			t.perform(a11y.ActionPress, a11y.ActionArgs{})
		case "AXIncrement":
			t.perform(a11y.ActionIncrement, a11y.ActionArgs{})
		case "AXDecrement":
			t.perform(a11y.ActionDecrement, a11y.ActionArgs{})
		case "AXScrollToVisible":
			t.perform(a11y.ActionScrollIntoView, a11y.ActionArgs{})
		}
	})
}

// AppKit reads the actions an element offers from the perform methods its class
// overrides, so elements come in a class for each set of them.
func pressMethods() []ns.Method {
	return []ns.Method{axPerform("accessibilityPerformPress", a11y.ActionPress)}
}

func adjustMethods() []ns.Method {
	return []ns.Method{
		axPerform("accessibilityPerformIncrement", a11y.ActionIncrement),
		axPerform("accessibilityPerformDecrement", a11y.ActionDecrement),
	}
}

// classFor names the element class for a node's actions.
func classFor(n *a11y.Node) string {
	press := n.HasAction(a11y.ActionPress)
	adjust := n.HasAction(a11y.ActionIncrement) || n.HasAction(a11y.ActionDecrement)
	switch {
	case press && adjust:
		return bothClass
	case press:
		return pressClass
	case adjust:
		return adjustClass
	}
	return elementClass
}

func elementMethods() []ns.Method {
	ms := append(sharedAccessibilityMethods(), selectionMethods()...)
	return append(append(ms, informalMethods("NSAccessibilityElement")...),
		actionByName(),
		axBool("isAccessibilityElement", func(target) bool { return true }),
		ax("accessibilityParent", "@@:", func(t target, c *ns.Call) { c.Return(t.parentObject()) }),
		ax("accessibilityWindow", "@@:", func(t target, c *ns.Call) { c.Return(t.br.w.win) }),
		ax("accessibilityTopLevelUIElement", "@@:", func(t target, c *ns.Call) { c.Return(t.br.w.win) }),
		ax("accessibilityFrame", encRect+"@:", func(t target, c *ns.Call) { c.ReturnRect(t.br.frame(t.bounds())) }),
		ax("accessibilityActivationPoint", encPoint+"@:", func(t target, c *ns.Call) {
			r := t.br.frame(t.bounds())
			c.ReturnPoint(ns.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		}),
	)
}

func flusherMethods() []ns.Method {
	return []ns.Method{{Sel: "flush", Types: "v@:", Do: func(c *ns.Call) {
		if br := flushers[c.Self]; br != nil {
			br.flush()
		}
	}}}
}

// span is the node's range, zero for none.
func span(n *a11y.Node) a11y.Range {
	if n.Range == nil {
		return a11y.Range{}
	}
	return *n.Range
}

// informalMethods are the older NSAccessibility protocol's, overridden for the
// attributes and the action the current one has no place for. Everything else
// is left to the class named, ours' superclass.
func informalMethods(super string) []ns.Method {
	extras := func(c *ns.Call) (target, []nsaccess.Extra, bool) {
		t, ok := resolve(c.Self)
		if !ok || t.col >= 0 {
			return t, nil, false
		}
		return t, nsaccess.Extras(&t.node), true
	}
	// with appends names to what the superclass lists.
	with := func(c *ns.Call, sel string, names []string) {
		list := ns.ID(ns.SendSuper(c.Self, super, sel))
		if len(names) == 0 {
			c.Return(list)
			return
		}
		add := make([]ns.ID, len(names))
		for i, n := range names {
			add[i] = ns.String(n)
		}
		if list == 0 {
			c.Return(ns.Array(add...))
			return
		}
		c.Return(ns.Send(list, "arrayByAddingObjectsFromArray:", ns.Array(add...)))
	}
	return []ns.Method{
		{Sel: "accessibilityAttributeNames", Types: "@@:", Do: func(c *ns.Call) {
			var names []string
			if _, l, ok := extras(c); ok {
				for _, x := range l {
					names = append(names, x.Name)
				}
			}
			with(c, "accessibilityAttributeNames", names)
		}},
		{Sel: "accessibilityAttributeValue:", Types: "@@:@", Do: func(c *ns.Call) {
			if t, l, ok := extras(c); ok {
				if name, err := ns.GoString(c.Int(0), 256); err == nil {
					for _, x := range l {
						if x.Name != name {
							continue
						}
						switch {
						case x.Elements != nil:
							c.Return(t.br.objects(x.Elements, 0, maxArray))
						case x.Value.Kind == nsaccess.String:
							c.Return(ns.String(x.Value.Str))
						default:
							c.Return(integerNumber(int(x.Value.Num)))
						}
						return
					}
				}
			}
			c.Return(ns.ID(ns.SendSuper(c.Self, super, "accessibilityAttributeValue:", c.Int(0))))
		}},
		{Sel: "accessibilityActionNames", Types: "@@:", Do: func(c *ns.Call) {
			var names []string
			if t, ok := resolve(c.Self); ok && t.col < 0 && t.node.HasAction(a11y.ActionScrollIntoView) {
				names = []string{"AXScrollToVisible"}
			}
			with(c, "accessibilityActionNames", names)
		}},
	}
}

// selectionMethods let a client choose what is selected in a container that
// takes several: all of it, none or some.
func selectionMethods() []ns.Method {
	set := func(sel string) ns.Method {
		return ax(sel, "v@:@", func(t target, c *ns.Call) {
			if !a11ytree.Multiselectable(&t.node) {
				return
			}
			list := ns.ID(c.Int(0))
			want := map[a11y.NodeID]bool{}
			for i := range min(int(ns.Send(list, "count")), maxArray) {
				if e := elements[ns.ID(ns.Send(list, "objectAtIndex:", uintptr(i)))]; e != nil && e.br == t.br {
					want[e.id] = true
				}
			}
			have := map[a11y.NodeID]bool{}
			for _, id := range a11ytree.Selected(t.br.p, t.id) {
				have[id] = true
				if !want[id] {
					t.br.press(id)
				}
			}
			for id := range want {
				if !have[id] {
					t.br.press(id)
				}
			}
		})
	}
	return []ns.Method{set("setAccessibilitySelectedChildren:"), set("setAccessibilitySelectedRows:")}
}

// press asks the program to press a node that takes it, as a click toggles an
// item of a list.
func (br *a11yBridge) press(id a11y.NodeID) {
	if n, ok := br.p.Node(id); ok && n.HasAction(a11y.ActionPress) {
		br.p.Perform(id, a11y.ActionPress, a11y.ActionArgs{})
	}
}
