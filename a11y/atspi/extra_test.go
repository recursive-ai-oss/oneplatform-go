package atspi

import (
	"context"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
)

// deskProvider offers what a window adds to its tree.
type deskProvider struct {
	*fakeProvider
	clipboard chan string
	active    func(bool)
}

func (p *deskProvider) CopyToClipboard(text string, done func(bool)) {
	p.clipboard <- text
	done(true)
}

func (p *deskProvider) PasteFromClipboard(done func(string, bool)) { done("new ", true) }

func (p *deskProvider) WatchWindowActive(f func(bool)) { p.active = f }

func (p *deskProvider) done() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.performed
	p.performed = nil
	return out
}

func richProvider() *deskProvider {
	press := []a11y.Action{a11y.ActionPress, a11y.ActionScrollIntoView}
	cell := func(id, row a11y.NodeID, role a11y.Role, name string, t *a11y.Table) a11y.Node {
		return a11y.Node{ID: id, Parent: row, Role: role, Name: name, Table: t}
	}
	nodes := []a11y.Node{
		{ID: 1, Role: a11y.RoleDocument, Children: []a11y.NodeID{2, 3, 10, 20, 30}},
		{ID: 2, Parent: 1, Role: a11y.RoleStaticText, Name: "Fruit", Text: "Fruit"},
		{ID: 3, Parent: 1, Role: a11y.RoleListBox, Children: []a11y.NodeID{4, 5},
			Relations: []a11y.Relation{{Kind: a11y.RelationLabelledBy, Targets: []a11y.NodeID{2}}}},
		{ID: 4, Parent: 3, Role: a11y.RoleOption, Name: "Apple", PosInSet: 1, SetSize: 2, Language: "en-GB",
			States: a11y.StateSelectable | a11y.StateSelected, Actions: press},
		{ID: 5, Parent: 3, Role: a11y.RoleOption, Name: "Pear", States: a11y.StateSelectable, Actions: press},
		{ID: 10, Parent: 1, Role: a11y.RoleTextField, Text: "old text", Value: "old text",
			Actions: []a11y.Action{a11y.ActionSetValue}},
		{ID: 20, Parent: 1, Role: a11y.RoleTable, Children: []a11y.NodeID{21, 22},
			Relations: []a11y.Relation{{Kind: a11y.RelationLabelledBy, Targets: []a11y.NodeID{2}}}},
		{ID: 21, Parent: 20, Role: a11y.RoleRow, Children: []a11y.NodeID{23, 24}},
		{ID: 22, Parent: 20, Role: a11y.RoleRow, Children: []a11y.NodeID{25}},
		cell(23, 21, a11y.RoleColumnHeader, "tall", &a11y.Table{RowIndex: 0, ColumnIndex: 0, RowSpan: 2, ColumnSpan: 1}),
		cell(24, 21, a11y.RoleColumnHeader, "head", &a11y.Table{RowIndex: 0, ColumnIndex: 1, RowSpan: 1, ColumnSpan: 1}),
		cell(25, 22, a11y.RoleCell, "under", &a11y.Table{RowIndex: 1, ColumnIndex: 1, RowSpan: 1, ColumnSpan: 1}),
		{ID: 30, Parent: 1, Role: a11y.RoleImage, Name: "logo", Description: "a red fox"},
	}
	p := &fakeProvider{nodes: map[a11y.NodeID]a11y.Node{}}
	for _, n := range nodes {
		p.nodes[n.ID] = n
	}
	return &deskProvider{fakeProvider: p, clipboard: make(chan string, 4)}
}

func TestRelationsSelectionTablesAndClipboard(t *testing.T) {
	f := startBus(t)
	p := richProvider()
	b := attach(t, f, p)
	got := make(chan *dbus.Message, 64)
	for _, i := range []string{ifEventObj, ifEventWin} {
		if _, err := f.client.Subscribe(context.Background(), dbus.MatchRule{Interface: i}, func(m *dbus.Message) { got <- m }); err != nil {
			t.Fatal(err)
		}
	}
	node := func(id a11y.NodeID) ref { return b.refOf(id) }
	for _, id := range []a11y.NodeID{2, 3, 4, 5, 10, 20, 23, 25, 30} {
		node(id)
	}

	type relation struct {
		Type    uint32
		Targets []struct {
			N string
			P dbus.ObjectPath
		}
	}
	for id, want := range map[a11y.NodeID][]uint32{3: {2}, 2: {1}, 4: nil} {
		var rels []relation
		if err := call(t, f.client, node(id), ifAccessible+".GetRelationSet").Store(&rels); err != nil {
			t.Fatal(err)
		}
		var types []uint32
		for _, r := range rels {
			types = append(types, r.Type)
		}
		if !slices.Equal(types, want) {
			t.Errorf("relations of %d = %v, want %v", id, types, want)
		}
	}

	var attrs map[string]string
	call(t, f.client, node(4), ifAccessible+".GetAttributes").Store(&attrs)
	if attrs["posinset"] != "1" || attrs["setsize"] != "2" {
		t.Errorf("attributes %v", attrs)
	}

	var obj struct {
		N string
		P dbus.ObjectPath
	}
	call(t, f.client, node(3), ifSelection+".GetSelectedChild", int32(0)).Store(&obj)
	if obj.P != nodePath(4) {
		t.Errorf("selected child %v", obj.P)
	}
	var ok bool
	call(t, f.client, node(3), ifSelection+".SelectChild", int32(1)).Store(&ok)
	if did := p.done(); !ok || !slices.Equal(did, []string{"5:Press:"}) {
		t.Errorf("select child: %v %v", ok, did)
	}
	call(t, f.client, node(3), ifSelection+".ClearSelection").Store(&ok)
	if ok {
		t.Error("a single selection was cleared")
	}
	call(t, f.client, node(5), ifComponent+".ScrollTo", uint32(0)).Store(&ok)
	if did := p.done(); !ok || !slices.Equal(did, []string{"5:ScrollIntoView:"}) {
		t.Errorf("scroll: %v %v", ok, did)
	}

	var n32 int32
	call(t, f.client, node(20), ifTable+".GetRowExtentAt", int32(1), int32(0)).Store(&n32)
	if n32 != 2 {
		t.Errorf("row extent %d", n32)
	}
	call(t, f.client, node(20), ifTable+".GetAccessibleAt", int32(1), int32(1)).Store(&obj)
	if obj.P != nodePath(25) {
		t.Errorf("cell at 1,1 = %v", obj.P)
	}
	var v dbus.Variant
	call(t, f.client, node(20), "org.freedesktop.DBus.Properties.Get", ifTable, "Caption").Store(&v)
	if s, is := v.Value.(dbus.Struct); !is || s[1] != nodePath(2) {
		t.Errorf("caption %v", v.Value)
	}
	var desc string
	call(t, f.client, node(20), ifTable+".GetColumnDescription", int32(1)).Store(&desc)
	if desc != "head" {
		t.Errorf("column description %q", desc)
	}

	var w, h int32
	if err := call(t, f.client, node(30), ifImage+".GetImageSize").Store(&w, &h); err != nil {
		t.Error(err)
	}

	call(t, f.client, node(10), ifEditable+".CutText", int32(0), int32(4)).Store(&ok)
	if did, clip := p.done(), <-p.clipboard; !ok || clip != "old " || !slices.Equal(did, []string{"10:SetValue:text"}) {
		t.Errorf("cut: %v %q %v", ok, clip, did)
	}
	call(t, f.client, node(10), ifEditable+".PasteText", int32(4)).Store(&ok)
	if did := p.done(); !ok || !slices.Equal(did, []string{"10:SetValue:old new text"}) {
		t.Errorf("paste: %v %v", ok, did)
	}

	// Selecting the other option is told on the list; the window going and
	// coming back is told on the frame.
	pear, _ := p.Node(5)
	pear.States |= a11y.StateSelected
	p.set(pear)
	b.Notify(a11y.Notification{Kind: a11y.NotifyStates, Node: 5})
	p.active(false)
	p.active(true)
	seen := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for !(seen["SelectionChanged"] && seen["Deactivate"] && seen["Activate"]) {
		select {
		case m := <-got:
			seen[m.Member] = true
		case <-deadline:
			t.Fatalf("events seen: %v", seen)
		}
	}
}

// Static text is read by laid-out line, and each character has its place.
func TestTextLinesOverTheBus(t *testing.T) {
	f := startBus(t)
	p := &fakeProvider{nodes: map[a11y.NodeID]a11y.Node{
		1: {ID: 1, Role: a11y.RoleDocument, Children: []a11y.NodeID{2}},
		2: {ID: 2, Parent: 1, Role: a11y.RoleStaticText, Name: "ab cd", Text: "ab cd", Lines: []a11y.TextLine{
			{Start: 0, End: 3, Bounds: a11y.Rect{Width: 30, Height: 10}, Edges: []float64{0, 10, 20, 30}},
			{Start: 3, End: 5, Bounds: a11y.Rect{Y: 10, Width: 20, Height: 10}, Edges: []float64{0, 10, 20}},
		}},
	}}
	b := attach(t, f, p)
	r := b.refOf(2)
	var s struct {
		S    string
		A, B int32
	}
	call(t, f.client, r, ifText+".GetStringAtOffset", int32(4), uint32(granLine)).Store(&s)
	if s.S != "cd" || s.A != 3 {
		t.Errorf("line %+v", s)
	}
	var e struct{ X, Y, W, H int32 }
	call(t, f.client, r, ifText+".GetCharacterExtents", int32(4), uint32(1)).Store(&e)
	if e.X != 10 || e.Y != 10 || e.W != 10 {
		t.Errorf("extents %+v", e)
	}
	var at int32
	call(t, f.client, r, ifText+".GetOffsetAtPoint", int32(12), int32(15), uint32(1)).Store(&at)
	if at != 4 {
		t.Errorf("offset at point %d", at)
	}
}
