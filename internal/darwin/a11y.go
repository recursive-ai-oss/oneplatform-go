//go:build darwin && !ios && (amd64 || arm64)

package darwin

// The NSAccessibility bridge. The window's content view stands for the
// provider's root node; every other node is an NSAccessibilityElement made the
// first time a client reaches it and kept until the node goes away. Nothing is
// cached about a node: each question is answered from the provider, so an
// answer is never stale.
//
// AppKit asks on the main thread, from inside the event loop, so the provider
// is only called there. Notifications may come from any goroutine: they are
// queued and the main thread is asked to post them.

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/nsaccess"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const (
	viewClass    = "OnePlatformView"
	elementClass = "OnePlatformAccessibilityElement"
	pressClass   = "OnePlatformAccessibilityPressElement"
	adjustClass  = "OnePlatformAccessibilityAdjustElement"
	bothClass    = "OnePlatformAccessibilityPressAdjustElement"
	flusherClass = "OnePlatformAccessibilityFlusher"
)

type a11yBridge struct {
	w *win
	p a11y.Provider

	closed, active atomic.Bool
	onActive       func() // main thread; told at the first question

	mu        sync.Mutex
	pending   []a11y.Notification
	scheduled bool
	flusher   ns.ID // receives the flush on the main thread; 0 once torn down

	// Main thread only.
	nodes   map[a11y.NodeID]*element
	cols    map[column]*element
	layouts map[a11y.NodeID]*a11ytree.Layout
}

type column struct {
	table a11y.NodeID
	index int
}

// element is one NSAccessibilityElement of ours: a node, or a column of a
// table (which the node tree does not have).
type element struct {
	br  *a11yBridge
	obj ns.ID
	id  a11y.NodeID // the node; the table for a column
	col int         // the column's index, or -1
	cls string      // the Objective-C class of obj
}

// Elements and flushers by object. Main thread only.
var (
	elements = map[ns.ID]*element{}
	flushers = map[ns.ID]*a11yBridge{}
)

// Accessibility serves p's tree as the accessibility tree of the window's
// content. A second call replaces the first bridge. Main thread only.
func (w *win) Accessibility(p a11y.Provider, onActive func()) (a11y.Bridge, error) {
	if !ns.IsMainThread() {
		return nil, errors.New("darwin: accessibility must be attached on the main goroutine")
	}
	if w.closed {
		return nil, backend.ErrClosed
	}
	if w.a11y != nil {
		w.a11y.Close()
	}
	br := &a11yBridge{w: w, p: p, onActive: onActive, nodes: map[a11y.NodeID]*element{}, cols: map[column]*element{}}
	ns.Pool(func() { br.flusher = ns.New(flusherClass) })
	flushers[br.flusher] = br
	w.a11y = br
	return br, nil
}

// Notify queues a change for the main thread to post.
func (br *a11yBridge) Notify(n a11y.Notification) {
	if br.closed.Load() || !br.active.Load() {
		return
	}
	br.mu.Lock()
	defer br.mu.Unlock()
	br.pending = nsaccess.Add(br.pending, n)
	br.schedule()
}

// schedule asks the main run loop to call flush, once. br.mu is held.
func (br *a11yBridge) schedule() {
	if br.scheduled || br.flusher == 0 {
		return
	}
	br.scheduled = true
	ns.Pool(func() {
		ns.Send(br.flusher, "performSelectorOnMainThread:withObject:waitUntilDone:", ns.Sel("flush"), 0, 0)
	})
}

// Active reports whether anything has asked about the window's tree.
func (br *a11yBridge) Active() bool { return !br.closed.Load() && br.active.Load() }

// Activations is 1 once something has asked about the tree.
func (br *a11yBridge) Activations() int {
	if br.active.Load() {
		return 1
	}
	return 0
}

// Err is nil: the bridge has no connection that can fail.
func (br *a11yBridge) Err() error { return nil }

// Close removes the tree. It is safe from any goroutine.
func (br *a11yBridge) Close() error {
	if br.closed.Swap(true) {
		return nil
	}
	if ns.IsMainThread() {
		ns.Pool(br.teardown)
		return nil
	}
	br.mu.Lock()
	defer br.mu.Unlock()
	br.scheduled = false
	br.schedule()
	return nil
}

func (br *a11yBridge) teardown() {
	br.mu.Lock()
	flusher := br.flusher
	br.flusher, br.pending = 0, nil
	br.mu.Unlock()
	if flusher == 0 {
		return
	}
	if br.w.a11y == br {
		br.w.a11y = nil
	}
	for id, e := range br.nodes {
		delete(br.nodes, id)
		e.destroy(br.active.Load())
	}
	for k, e := range br.cols {
		delete(br.cols, k)
		e.destroy(br.active.Load())
	}
	delete(flushers, flusher)
	ns.Release(flusher)
}

func (e *element) destroy(tell bool) {
	if tell {
		ns.PostAccessibilityNotification(e.obj, "AXUIElementDestroyed", 0)
	}
	delete(elements, e.obj)
	// It may be the receiver of the call in progress.
	ns.Send(e.obj, "autorelease")
}

// flush posts the queued notifications. Main thread only.
func (br *a11yBridge) flush() {
	if br.closed.Load() {
		br.teardown()
		return
	}
	br.mu.Lock()
	q := br.pending
	br.pending, br.scheduled = nil, false
	br.mu.Unlock()
	if len(q) > 0 {
		br.layouts = nil
	}
	q = nsaccess.Merge(q, func(id a11y.NodeID) a11y.NodeID {
		n, _ := br.p.Node(id)
		return n.Parent
	})
	for _, n := range q {
		if n.Kind == a11y.NotifyStructure {
			br.prune()
			break
		}
	}
	for _, n := range q {
		if br.closed.Load() {
			return
		}
		br.post(n)
	}
}

// prune drops the elements of nodes that are gone.
func (br *a11yBridge) prune() {
	for id, e := range br.nodes {
		if _, ok := br.p.Node(id); !ok {
			delete(br.nodes, id)
			e.destroy(true)
		}
	}
	for k, e := range br.cols {
		t, ok := br.p.Node(k.table)
		if !ok || k.index >= br.columnCount(&t) {
			delete(br.cols, k)
			e.destroy(true)
		}
	}
}

func (br *a11yBridge) post(n a11y.Notification) {
	if n.Kind == a11y.NotifyAnnounce || n.Kind == a11y.NotifyLiveRegion {
		var region *a11y.Node
		if v, ok := br.p.Node(n.Node); ok {
			region = &v
		}
		text, priority, ok := nsaccess.Announcement(n, region)
		if !ok {
			return
		}
		keys := ns.Array(ns.Constant("NSAccessibilityAnnouncementKey"), ns.Constant("NSAccessibilityPriorityKey"))
		vals := ns.Array(ns.String(text),
			ns.Send(ns.Class("NSNumber"), "numberWithInteger:", uintptr(nsaccess.AnnouncementPriority(priority))))
		info := ns.Send(ns.Class("NSDictionary"), "dictionaryWithObjects:forKeys:", vals, keys)
		ns.PostAccessibilityNotification(br.w.win, "AXAnnouncementRequested", info)
		return
	}
	id := n.Node
	if n.Kind == a11y.NotifyFocus && id == 0 {
		id = br.p.Focused()
	}
	node, ok := br.p.Node(id)
	// A client cannot know an element it has never reached, except the one
	// that takes focus.
	existing := func(id a11y.NodeID) ns.ID {
		if id == br.p.Root() {
			return br.w.view
		}
		if e := br.nodes[id]; e != nil {
			return e.obj
		}
		return 0
	}
	target := existing(id)
	if target == 0 && ok && n.Kind == a11y.NotifyFocus {
		target = br.object(id)
	}
	var np *a11y.Node
	if ok {
		np = &node
	}
	for _, p := range nsaccess.Posts(n.Kind, np) {
		t := target
		if p.OnParent {
			t = existing(node.Parent)
		}
		if t != 0 {
			ns.PostAccessibilityNotification(t, p.Name, 0)
		}
	}
}

// object returns the accessibility object of a node, making the element if
// needed; 0 when the provider has no such node.
func (br *a11yBridge) object(id a11y.NodeID) ns.ID {
	if id == 0 {
		return 0
	}
	if id == br.p.Root() {
		return br.w.view
	}
	n, ok := br.p.Node(id)
	if !ok {
		return 0
	}
	cls := classFor(&n)
	if e := br.nodes[id]; e != nil {
		if e.cls == cls {
			return e.obj
		}
		// The node's actions changed: it takes an element of another class.
		delete(br.nodes, id)
		e.destroy(true)
	}
	e := br.newElement(id, -1, cls)
	if e == nil {
		return 0
	}
	br.nodes[id] = e
	return e.obj
}

func (br *a11yBridge) columnObject(table a11y.NodeID, index int) ns.ID {
	k := column{table, index}
	if e := br.cols[k]; e != nil {
		return e.obj
	}
	e := br.newElement(table, index, elementClass)
	if e == nil {
		return 0
	}
	br.cols[k] = e
	return e.obj
}

func (br *a11yBridge) newElement(id a11y.NodeID, col int, cls string) *element {
	obj := ns.New(cls)
	if obj == 0 {
		return nil
	}
	e := &element{br: br, obj: obj, id: id, col: col, cls: cls}
	elements[obj] = e
	return e
}

// frame converts window coordinates (points from the content's top left) to
// screen coordinates.
func (br *a11yBridge) frame(r a11y.Rect) ns.Rect {
	for _, v := range [4]float64{r.X, r.Y, r.Width, r.Height} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return ns.Rect{}
		}
	}
	// The view's origin is its bottom left.
	h := ns.GetRect(br.w.view, "bounds").H
	v := ns.Rect{X: r.X, Y: h - r.Y - r.Height, W: r.Width, H: r.Height}
	inWindow := ns.RectRect(br.w.view, "convertRect:toView:", v, 0)
	return ns.RectRect(br.w.win, "convertRectToScreen:", inWindow)
}

// hit returns the object at a point in screen coordinates.
func (br *a11yBridge) hit(x, y float64) ns.ID {
	inWindow := ns.RectRect(br.w.win, "convertRectFromScreen:", ns.Rect{X: x, Y: y})
	p := ns.PointPoint(br.w.view, "convertPoint:fromView:", ns.Point{X: inWindow.X, Y: inWindow.Y}, 0)
	h := ns.GetRect(br.w.view, "bounds").H
	if obj := br.object(br.p.HitTest(p.X, h-p.Y)); obj != 0 {
		return obj
	}
	return br.w.view
}

// target is what a question is about.
type target struct {
	br   *a11yBridge
	id   a11y.NodeID
	col  int
	node a11y.Node
	root bool
}

// resolve finds the node behind the receiver of a callback.
func resolve(self ns.ID) (t target, ok bool) {
	if e := elements[self]; e != nil {
		t = target{br: e.br, id: e.id, col: e.col}
	} else if w := owners[self]; w != nil && !w.closed && w.a11y != nil {
		t = target{br: w.a11y, id: w.a11y.p.Root(), col: -1, root: true}
	} else {
		return t, false
	}
	if t.br.closed.Load() || t.br.w.closed {
		return t, false
	}
	if !t.br.active.Swap(true) && t.br.onActive != nil {
		t.br.onActive()
	}
	t.node, ok = t.br.p.Node(t.id)
	if t.col >= 0 {
		// A column is its own thing: only its place in the table is shared.
		t.node = a11y.Node{ID: t.id, Parent: t.id, Role: a11y.RoleGeneric}
	}
	return t, ok
}

// perform asks the program to act, if the node accepts the action.
func (t target) perform(a a11y.Action, args a11y.ActionArgs) bool {
	// A node that can take focus is given it, whatever actions it lists: a
	// button lists press alone.
	asked := t.node.HasAction(a) || a == a11y.ActionFocus && t.node.States.Has(a11y.StateFocusable)
	return t.col < 0 && asked && t.br.p.Perform(t.id, a, args)
}

// maxArray is the most elements a whole-array answer holds; a client reads
// more a range at a time.
const maxArray = 1000

// objects returns the autoreleased NSArray of the objects of at most count ids
// starting at index.
func (br *a11yBridge) objects(ids []a11y.NodeID, index, count uint) ns.ID {
	start := min(index, uint(len(ids)))
	ids = ids[start:]
	ids = ids[:min(count, uint(len(ids)), 1<<16)]
	out := make([]ns.ID, 0, len(ids))
	for _, id := range ids {
		if o := br.object(id); o != 0 {
			out = append(out, o)
		}
	}
	return ns.Array(out...)
}

// Bounds on what a table walk visits.
const (
	maxRows     = 1 << 20
	maxNest     = 64
	columnProbe = 256 // rows looked at to count columns
)

// kids appends the children of n, leaving out the node itself and the root.
func (br *a11yBridge) kids(n *a11y.Node) []a11y.NodeID {
	root := br.p.Root()
	out := make([]a11y.NodeID, 0, len(n.Children))
	for _, c := range n.Children {
		if c != 0 && c != n.ID && c != root {
			out = append(out, c)
		}
	}
	return out
}

// rows lists the rows of a table (looking through row groups) or the items of
// a tree that are showing, in reading order, at most limit of them.
func (br *a11yBridge) rows(n *a11y.Node, limit int) []a11y.NodeID {
	var out []a11y.NodeID
	want := a11y.RoleRow
	if n.Role == a11y.RoleTree {
		want = a11y.RoleTreeItem
	}
	visited := 0
	var walk func(n *a11y.Node, depth int)
	walk = func(n *a11y.Node, depth int) {
		for _, c := range br.kids(n) {
			if len(out) >= limit || visited >= maxRows {
				return
			}
			visited++
			k, ok := br.p.Node(c)
			if !ok {
				continue
			}
			isRow := k.Role == want
			if isRow {
				out = append(out, c)
			}
			through := !isRow && (k.Role == a11y.RoleRowGroup || k.Role == a11y.RoleGroup || k.Role == a11y.RoleGeneric)
			open := want == a11y.RoleTreeItem && isRow &&
				(!k.States.Has(a11y.StateExpandable) || k.States.Has(a11y.StateExpanded))
			if (through || open) && depth < maxNest {
				walk(&k, depth+1)
			}
		}
	}
	walk(n, 0)
	return out
}

func (br *a11yBridge) cells(row a11y.NodeID) []a11y.NodeID {
	n, ok := br.p.Node(row)
	if !ok {
		return nil
	}
	var out []a11y.NodeID
	for _, c := range br.kids(&n) {
		if k, ok := br.p.Node(c); ok && nsaccess.IsCell(k.Role) {
			out = append(out, c)
		}
	}
	return out
}

// layout returns a table's rows, cells and spans, read once until the
// application reports a change.
func (br *a11yBridge) layout(table a11y.NodeID) *a11ytree.Layout {
	if l := br.layouts[table]; l != nil {
		return l
	}
	if br.layouts == nil {
		br.layouts = map[a11y.NodeID]*a11ytree.Layout{}
	}
	l := a11ytree.Of(br.p, table)
	br.layouts[table] = l
	return l
}

// cell is a cell's place in its table; a node that is not one has no extent.
func (br *a11yBridge) cell(id a11y.NodeID) a11ytree.Cell {
	if table, ok := a11ytree.TableOf(br.p, id); ok {
		c, _ := br.layout(table).Cell(id)
		return c
	}
	return a11ytree.Cell{}
}

func (br *a11yBridge) columnCount(table *a11y.Node) int {
	return min(br.layout(table.ID).Cols, maxArray)
}

// columnCells lists the cells over a column, spanning ones included.
func (br *a11yBridge) columnCells(table *a11y.Node, index, limit int) []a11y.NodeID {
	var out []a11y.NodeID
	for _, c := range br.layout(table.ID).Cells {
		if index >= c.Col && index < c.Col+c.ColSpan && len(out) < limit {
			out = append(out, c.ID)
		}
	}
	return out
}

// above returns the nearest ancestor of n with the role.
func (br *a11yBridge) above(n a11y.Node, role a11y.Role) (a11y.Node, bool) {
	for range maxNest {
		p, ok := br.p.Node(n.Parent)
		if !ok {
			break
		}
		if p.Role == role {
			return p, true
		}
		n = p
	}
	return a11y.Node{}, false
}

// rowIndex is the place of a row or tree item among its container's rows.
func (br *a11yBridge) rowIndex(n a11y.Node) (int, bool) {
	role := a11y.RoleTable
	if n.Role == a11y.RoleTreeItem {
		role = a11y.RoleTree
	}
	c, ok := br.above(n, role)
	if !ok {
		return 0, false
	}
	for i, id := range br.rows(&c, maxRows) {
		if id == n.ID {
			return i, true
		}
	}
	return 0, false
}

// list returns the node ids behind an array attribute of a node.
func (t target) list(attr string) []a11y.NodeID {
	br, n := t.br, &t.node
	if t.col >= 0 {
		table, ok := br.p.Node(t.id)
		if !ok || attr != "AXChildren" {
			return nil
		}
		return br.columnCells(&table, t.col, maxRows)
	}
	isList := n.Role == a11y.RoleTable || n.Role == a11y.RoleTree
	switch attr {
	case "AXChildren":
		return br.kids(n)
	case "AXRows":
		if isList {
			return br.rows(n, maxRows)
		}
	case "AXVisibleRows":
		if isList {
			var out []a11y.NodeID
			for _, id := range br.rows(n, maxRows) {
				if r, ok := br.p.Node(id); ok && overlaps(r.Bounds, n.Bounds) {
					out = append(out, id)
				}
			}
			return out
		}
	case "AXSelectedRows", "AXSelectedChildren":
		ids := br.kids(n)
		if isList {
			ids = br.rows(n, maxRows)
		}
		var out []a11y.NodeID
		for _, id := range ids {
			if k, ok := br.p.Node(id); ok && k.States.Has(a11y.StateSelected) {
				out = append(out, id)
			}
		}
		return out
	case "AXTabs":
		var out []a11y.NodeID
		for _, id := range br.kids(n) {
			if k, ok := br.p.Node(id); ok && k.Role == a11y.RoleTab {
				out = append(out, id)
			}
		}
		return out
	}
	return nil
}

func overlaps(a, b a11y.Rect) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

func (t target) columns() []ns.ID {
	if t.col >= 0 || t.node.Role != a11y.RoleTable {
		return nil
	}
	var out []ns.ID
	for i := range t.br.columnCount(&t.node) {
		if o := t.br.columnObject(t.id, i); o != 0 {
			out = append(out, o)
		}
	}
	return out
}

func (t target) identifier() string {
	s := "oneplatform-" + strconv.FormatInt(int64(t.id), 10)
	if t.col >= 0 {
		s += "-column-" + strconv.Itoa(t.col)
	}
	return s
}

func (t target) role() nsaccess.Role {
	if t.col >= 0 {
		return nsaccess.Role{Role: "AXColumn"}
	}
	// The options of a drop-down list are the items of its menu.
	if t.node.Role == a11y.RoleOption {
		if c, ok := t.br.above(t.node, a11y.RoleComboBox); ok && nsaccess.IsPopUp(&c) {
			return nsaccess.Role{Role: "AXMenuItem"}
		}
	}
	return nsaccess.RoleOf(&t.node)
}

// bounds is the node's rectangle; a column's covers its cells.
func (t target) bounds() a11y.Rect {
	if t.col < 0 {
		return t.node.Bounds
	}
	var r a11y.Rect
	table, ok := t.br.p.Node(t.id)
	if !ok {
		return r
	}
	for i, id := range t.br.columnCells(&table, t.col, maxArray) {
		n, ok := t.br.p.Node(id)
		if !ok {
			continue
		}
		b := n.Bounds
		if i == 0 {
			r = b
			continue
		}
		x, y := min(r.X, b.X), min(r.Y, b.Y)
		r = a11y.Rect{X: x, Y: y, Width: max(r.X+r.Width, b.X+b.Width) - x, Height: max(r.Y+r.Height, b.Y+b.Height) - y}
	}
	return r
}
