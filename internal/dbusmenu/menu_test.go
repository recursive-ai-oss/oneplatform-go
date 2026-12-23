package dbusmenu

import (
	"fmt"
	"reflect"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/menu"
)

func TestParseShortcut(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []string
	}{
		{"Ctrl+Shift+S", []string{"Control", "Shift", "S"}},
		{"alt+F4", []string{"Alt", "F4"}},
		{"Super+Return", []string{"Super", "Return"}},
		{"Ctrl++", []string{"Control", "plus"}},
		{"+", []string{"plus"}},
		{"x", []string{"X"}},
		{"", nil},
		{"Ctrl+", nil},
		{"Hyper+S", nil},
		{"Ctrl+a+b", nil},
	} {
		if got := parseShortcut(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseShortcut(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestMenuIDsAreStableAcrossReplacement(t *testing.T) {
	m := New([]menu.Item{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}, false, nil)
	_, l1, _ := m.layout(0, -1, nil)
	idA := l1.Children[0].Value.(layoutNode).ID
	rev := m.Set([]menu.Item{{ID: "b", Label: "B"}, {ID: "a", Label: "A2"}})
	_, l2, _ := m.layout(0, -1, nil)
	if rev != 2 {
		t.Fatalf("revision %d", rev)
	}
	if got := l2.Children[1].Value.(layoutNode).ID; got != idA {
		t.Fatalf("item a changed id from %d to %d", idA, got)
	}
	if _, _, ok := m.layout(77, 1, nil); ok {
		t.Fatal("unknown parent accepted")
	}
}

func TestMenuLayoutDepthAndProperties(t *testing.T) {
	m := New([]menu.Item{{ID: "p", Label: "P", Children: []menu.Item{{ID: "k", Label: "K", Disabled: true}}}}, false, nil)
	_, l, _ := m.layout(0, 1, []string{"label"})
	p := l.Children[0].Value.(layoutNode)
	if len(p.Children) != 0 {
		t.Fatalf("depth 1 returned grandchildren")
	}
	if len(p.Props) != 1 {
		t.Fatalf("property filter returned %v", p.Props)
	}
	_, l, _ = m.layout(0, -1, nil)
	k := l.Children[0].Value.(layoutNode).Children[0].Value.(layoutNode)
	if v := k.Props["enabled"]; v.Value != false {
		t.Fatalf("disabled item props %v", k.Props)
	}
}

func bigMenu(n int) []menu.Item {
	items := make([]menu.Item, n)
	for i := range items {
		items[i] = menu.Item{ID: fmt.Sprint("i", i), Label: fmt.Sprint("Item ", i), Icon: "edit-copy", Shortcut: "Ctrl+Shift+S"}
	}
	return items
}

func BenchmarkLayoutMarshal100(b *testing.B) {
	m := New(bigMenu(100), false, nil)
	rev, l, _ := m.layout(0, -1, nil)
	msg := dbus.NewMethodCall("", "/MenuBar", Iface, "GetLayout")
	reply := &dbus.Message{Type: dbus.MessageType(2), Serial: 1, ReplySerial: 1, Body: []any{rev, l}, Signature: "u(ia{sv}av)"}
	if _, err := reply.Marshal(); err != nil {
		b.Fatal(err)
	}
	_ = msg
	b.ReportAllocs()
	for b.Loop() {
		_, l, _ := m.layout(0, -1, nil)
		reply.Body = []any{rev, l}
		if _, err := reply.Marshal(); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzParseShortcut(f *testing.F) {
	for _, s := range []string{"Ctrl+Shift+S", "+", "Ctrl++", "", "a+b+c", "\x00+x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := parseShortcut(s)
		if out != nil && len(out) == 0 {
			t.Fatal("empty non-nil result")
		}
	})
}

func FuzzMenuRequests(f *testing.F) {
	f.Add(int32(0), int32(-1), "label", "clicked")
	f.Add(int32(-5), int32(1<<30), "", "")
	f.Fuzz(func(t *testing.T, id, depth int32, name, event string) {
		m := New(bigMenu(5), false, func(string) {})
		m.layout(id, depth, []string{name})
		m.groupProps([]int32{id, 0, 1}, []string{name})
		m.event(id, event)
	})
}

func TestDBusLabel(t *testing.T) {
	for in, want := range map[string]string{"&New": "_New", "Fish && Chips": "Fish & Chips", "a_b": "a__b", "&A &B": "_A B"} {
		if got := dbusLabel(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
