//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/backend"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// treeProvider serves a map of nodes; the tests run it on the main thread.
type treeProvider struct {
	nodes     map[a11y.NodeID]a11y.Node
	focus     a11y.NodeID
	performed []a11y.Action
	args      a11y.ActionArgs
}

func (p *treeProvider) Root() a11y.NodeID    { return 1 }
func (p *treeProvider) Focused() a11y.NodeID { return p.focus }

func (p *treeProvider) Node(id a11y.NodeID) (a11y.Node, bool) {
	n, ok := p.nodes[id]
	return n, ok
}

func (p *treeProvider) HitTest(x, y float64) a11y.NodeID {
	var hit a11y.NodeID
	for id, n := range p.nodes {
		if n.Bounds.Contains(x, y) && (hit == 0 || id > hit) {
			hit = id
		}
	}
	return hit
}

func (p *treeProvider) Perform(_ a11y.NodeID, a a11y.Action, args a11y.ActionArgs) bool {
	p.performed, p.args = append(p.performed, a), args
	return true
}

func (p *treeProvider) add(id, parent a11y.NodeID, n a11y.Node) {
	n.ID, n.Parent = id, parent
	p.nodes[id] = n
	if pn, ok := p.nodes[parent]; ok {
		pn.Children = append(pn.Children, id)
		p.nodes[parent] = pn
	}
}

func str(obj ns.ID, sel string, args ...uintptr) string {
	s, err := ns.GoString(ns.Send(obj, sel, args...), 1<<20)
	if err != nil {
		panic(err)
	}
	return s
}

func items(a ns.ID) (out []ns.ID) {
	for i := range ns.Send(a, "count") {
		out = append(out, ns.Send(a, "objectAtIndex:", i))
	}
	return out
}

func allowed(obj ns.ID, sel string) bool {
	return ns.Bool(obj, "isAccessibilitySelectorAllowed:", ns.Sel(sel))
}

func TestAccessibility(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, _ := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "a11y", Width: 400, Height: 300})
		if err != nil {
			panic(err)
		}
		w := bw.(*win)
		pump(t, b, 200*time.Millisecond)

		p := &treeProvider{nodes: map[a11y.NodeID]a11y.Node{}}
		p.add(1, 0, a11y.Node{Role: a11y.RoleGroup, Name: "root", Bounds: a11y.Rect{Width: 400, Height: 300}})
		p.add(2, 1, a11y.Node{Role: a11y.RoleTextArea, Name: "notes", Text: "a😀b\ncd", SelectionStart: 1, SelectionEnd: 2,
			Actions: []a11y.Action{a11y.ActionSetValue, a11y.ActionSetSelection, a11y.ActionFocus},
			Bounds:  a11y.Rect{X: 10, Y: 20, Width: 100, Height: 30}})
		p.add(3, 1, a11y.Node{Role: a11y.RoleTable, Bounds: a11y.Rect{X: 0, Y: 100, Width: 200, Height: 40}})
		p.add(4, 3, a11y.Node{Role: a11y.RoleGroup})
		for r := range a11y.NodeID(3) {
			row := 10 + r*10
			p.add(row, 4, a11y.Node{Role: a11y.RoleRow, Bounds: a11y.Rect{X: 0, Y: 100 + float64(r)*30, Width: 200, Height: 30}})
			for c := range a11y.NodeID(2) {
				p.add(row+1+c, row, a11y.Node{Role: a11y.RoleCell,
					Bounds: a11y.Rect{X: float64(c) * 100, Y: 100 + float64(r)*30, Width: 100, Height: 30}})
			}
		}
		p.add(5, 1, a11y.Node{Role: a11y.RoleSlider, Range: &a11y.Range{Value: 1, Max: 10},
			Actions: []a11y.Action{a11y.ActionSetValue, a11y.ActionIncrement}})
		p.add(6, 1, a11y.Node{Role: a11y.RoleTextField, Text: "hunter2", States: a11y.StatePassword})

		br, err := w.Accessibility(p, nil)
		if err != nil {
			panic(err)
		}
		asked := br.(interface{ Activations() int })
		if br.Active() || asked.Activations() != 0 {
			t.Log("asked before the test asked: the system reads new windows")
		}
		ns.Pool(func() {
			root := w.view
			if !ns.Bool(root, "isAccessibilityElement") || str(root, "accessibilityRole") != "AXGroup" ||
				str(root, "accessibilitySubrole") != "AXApplicationGroup" || str(root, "accessibilityIdentifier") != "oneplatform-1" {
				t.Error("root")
			}
			if !br.Active() || asked.Activations() != 1 {
				t.Error("not active after a question")
			}
			kids := items(ns.Send(root, "accessibilityChildren"))
			if len(kids) != 4 {
				t.Errorf("%d children", len(kids))
				return
			}
			area, table, slider, secret := kids[0], kids[1], kids[2], kids[3]
			if ns.Send(area, "accessibilityParent") != root || ns.Send(area, "accessibilityWindow") != w.win {
				t.Error("parent or window")
			}
			// Frames and hit testing agree, in screen coordinates.
			c := w.contentRect()
			f := ns.GetRect(area, "accessibilityFrame")
			if f != (ns.Rect{X: c.X + 10, Y: c.Y + c.H - 50, W: 100, H: 30}) {
				t.Errorf("frame %+v in %+v", f, c)
			}
			// A point comes back in two floating-point registers.
			if got := ns.GetPoint(area, "accessibilityActivationPoint"); got != (ns.Point{X: f.X + 50, Y: f.Y + 15}) {
				t.Errorf("activation point %+v of %+v", got, f)
			}
			if got := send2(root, "accessibilityHitTest:", f.X+5, f.Y+5); got != area {
				t.Errorf("hit %q", str(got, "accessibilityIdentifier"))
			}

			// Text in UTF-16 units.
			if ns.Send(area, "accessibilityNumberOfCharacters") != 7 ||
				ns.GetRange(area, "accessibilitySelectedTextRange") != (ns.Range{Location: 1, Length: 2}) ||
				str(area, "accessibilitySelectedText") != "😀" ||
				ns.Send(area, "accessibilityLineForIndex:", 5) != 1 ||
				ns.GetRange(area, "accessibilityRangeForLine:", 1) != (ns.Range{Location: 5, Length: 2}) ||
				str(area, "accessibilityStringForRange:", 3, 100) != "b\ncd" {
				t.Error("text attributes")
			}
			ns.Send(area, "setAccessibilitySelectedTextRange:", 3, 1000)
			if p.args.Start != 2 || p.args.End != 6 {
				t.Errorf("selection %+v", p.args)
			}
			ns.Send(area, "setAccessibilityValue:", ns.String("new"))
			if p.args.Text != "new" {
				t.Errorf("value %+v", p.args)
			}
			ns.Send(area, "setAccessibilityFocused:", 1)

			// A password is never handed out.
			if str(secret, "accessibilityValue") != "•••••••" || str(secret, "accessibilitySubrole") != "AXSecureTextField" ||
				!ns.Bool(secret, "isAccessibilityProtectedContent") {
				t.Error("password")
			}

			// Only what a node lists is offered or asked for.
			if !allowed(slider, "accessibilityPerformIncrement") || allowed(slider, "accessibilityPerformPress") ||
				allowed(slider, "accessibilitySelectedTextRange") || allowed(area, "accessibilityRows") {
				t.Error("allowed selectors")
			}
			n := len(p.performed)
			// Every action sent to every object, listed or not: none may raise,
			// and only listed ones reach the provider.
			for _, obj := range append([]ns.ID{root}, kids...) {
				for _, sel := range append([]string{"accessibilityPerformPress", "accessibilityPerformIncrement",
					"accessibilityPerformDecrement"}, refusedSelectors...) {
					if obj != slider && ns.Bool(obj, "respondsToSelector:", ns.Sel(sel)) {
						ns.Send(obj, sel)
					}
				}
			}
			ns.Send(slider, "accessibilityPerformPress")
			ns.Send(slider, "accessibilityPerformAction:", ns.String("AXPress"))
			ns.Send(slider, "accessibilityPerformAction:", ns.String("AXConfirm"))
			if len(p.performed) != n {
				t.Errorf("an unlisted action ran: %v", p.performed[n:])
			}
			ns.Send(slider, "accessibilityPerformAction:", ns.String("AXIncrement"))
			if len(p.performed) != n+1 {
				t.Error("a listed action sent by name did not run")
			}
			p.performed = p.performed[:n]
			ns.Send(slider, "setAccessibilityValue:", number(70))
			if !p.args.HasNumber || p.args.Number != 10 {
				t.Errorf("number %+v", p.args)
			}
			want := []a11y.Action{a11y.ActionSetSelection, a11y.ActionSetValue, a11y.ActionFocus, a11y.ActionSetValue}
			if !slices.Equal(p.performed, want) {
				t.Errorf("performed %v", p.performed)
			}

			// Tables, through row groups.
			rows := items(ns.Send(table, "accessibilityRows"))
			cols := items(ns.Send(table, "accessibilityColumns"))
			if len(rows) != 3 || len(cols) != 2 || ns.Send(table, "accessibilityRowCount") != 3 ||
				ns.Send(table, "accessibilityColumnCount") != 2 {
				t.Errorf("%d rows, %d columns", len(rows), len(cols))
				return
			}
			if v := items(ns.Send(table, "accessibilityVisibleRows")); len(v) != 2 {
				t.Errorf("%d visible rows", len(v))
			}
			cell := items(ns.Send(rows[2], "accessibilityChildren"))[1]
			if ns.Send(rows[2], "accessibilityIndex") != 2 ||
				ns.GetRange(cell, "accessibilityRowIndexRange") != (ns.Range{Location: 2, Length: 1}) ||
				ns.GetRange(cell, "accessibilityColumnIndexRange") != (ns.Range{Location: 1, Length: 1}) {
				t.Error("cell position")
			}
			if str(cols[1], "accessibilityRole") != "AXColumn" || ns.Send(cols[1], "accessibilityIndex") != 1 ||
				len(items(ns.Send(cols[1], "accessibilityChildren"))) != 3 || ns.GetRect(cols[1], "accessibilityFrame").W != 100 {
				t.Error("column")
			}
			// Ranged array reads.
			attr := ns.String("AXRows")
			if ns.Send(table, "accessibilityArrayAttributeCount:", attr) != 3 {
				t.Error("array count")
			}
			part := items(ns.Send(table, "accessibilityArrayAttributeValues:index:maxCount:", attr, 1, 1))
			if len(part) != 1 || part[0] != rows[1] {
				t.Error("array range")
			}
			if len(items(ns.Send(table, "accessibilityArrayAttributeValues:index:maxCount:", attr, ^uintptr(0), ^uintptr(0)))) != 0 {
				t.Error("array beyond the end")
			}
		})

		// An element's class follows its node's actions.
		ns.Pool(func() {
			slider := items(ns.Send(w.view, "accessibilityChildren"))[2]
			if !ns.Bool(slider, "isKindOfClass:", ns.Class(adjustClass)) {
				t.Error("the slider is not adjustable")
			}
			n := p.nodes[5]
			n.Actions = append(n.Actions, a11y.ActionPress)
			p.nodes[5] = n
			changed := items(ns.Send(w.view, "accessibilityChildren"))[2]
			if changed == slider || !ns.Bool(changed, "isKindOfClass:", ns.Class(bothClass)) {
				t.Error("the element kept its class")
			}
			k := len(p.performed)
			if !ns.Bool(changed, "accessibilityPerformPress") || !ns.Bool(changed, "accessibilityPerformIncrement") ||
				len(p.performed) != k+2 {
				t.Error("an inherited action did not run")
			}
		})

		// Notifications from another goroutine are posted by the loop, and a
		// structure change drops the elements of nodes that are gone.
		p.focus = 2
		before := len(elements)
		for _, id := range []a11y.NodeID{30, 31, 32} {
			delete(p.nodes, id)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			br.Notify(a11y.Notification{Kind: a11y.NotifyFocus, Node: 2})
			br.Notify(a11y.Notification{Kind: a11y.NotifyStructure, Node: 3})
			br.Notify(a11y.Notification{Kind: a11y.NotifyStates, Node: 2})
			br.Notify(a11y.Notification{Kind: a11y.NotifyAnnounce, Text: "Saved", Priority: a11y.PriorityAssertive})
		}()
		<-done
		pump(t, b, 200*time.Millisecond)
		if got := br.(*a11yBridge); len(got.pending) != 0 || got.scheduled {
			t.Error("notifications were not flushed")
		}
		if len(elements) >= before {
			t.Errorf("elements %d, before %d", len(elements), before)
		}

		// Closing from another goroutine takes the tree down on the loop.
		go func() { br.Close() }()
		pump(t, b, 200*time.Millisecond)
		br.Notify(a11y.Notification{Kind: a11y.NotifyFocus, Node: 2})
		if len(elements) != 0 || len(flushers) != 0 || w.a11y != nil || br.Active() {
			t.Errorf("after close: %d elements, %d flushers", len(elements), len(flushers))
		}
		ns.Pool(func() {
			if ns.Bool(w.view, "isAccessibilityElement") || str(w.view, "accessibilityRole") != "AXUnknown" {
				t.Error("the view still answers for the tree")
			}
		})

		// The window takes its bridge with it.
		br, err = w.Accessibility(p, nil)
		if err != nil {
			panic(err)
		}
		ns.Pool(func() { ns.Send(w.view, "accessibilityChildren") })
		w.Close()
		if len(elements) != 0 || len(flushers) != 0 {
			t.Errorf("after the window closed: %d elements, %d flushers", len(elements), len(flushers))
		}
	})
}

// send2 sends a message that takes an NSPoint and returns an object.
func send2(obj ns.ID, sel string, x, y float64) ns.ID { return ns.SendF(obj, sel, nil, x, y) }
