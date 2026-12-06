package shell

import (
	"fmt"
	"reflect"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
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
	m := newDBusMenu([]MenuItem{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}, nil)
	_, l1, _ := m.layout(0, -1, nil)
	idA := l1.Children[0].Value.(layoutNode).ID
	rev := m.set([]MenuItem{{ID: "b", Label: "B"}, {ID: "a", Label: "A2"}})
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
	m := newDBusMenu([]MenuItem{{ID: "p", Label: "P", Children: []MenuItem{{ID: "k", Label: "K", Disabled: true}}}}, nil)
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

// bigMenu has n flat items.
func bigMenu(n int) []MenuItem {
	items := make([]MenuItem, n)
	for i := range items {
		items[i] = MenuItem{ID: fmt.Sprint("i", i), Label: fmt.Sprint("Item ", i), Icon: "edit-copy", Shortcut: "Ctrl+Shift+S"}
	}
	return items
}

func BenchmarkLayoutMarshal100(b *testing.B) {
	m := newDBusMenu(bigMenu(100), nil)
	rev, l, _ := m.layout(0, -1, nil)
	msg := dbus.NewMethodCall("", "/MenuBar", menuIface, "GetLayout")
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

func BenchmarkTrayPropertyRead(b *testing.B) {
	t := &Tray{opts: TrayOptions{ID: "app", Title: "App", IconName: "x", Tooltip: Tooltip{Title: "a", Text: "b"}}}
	get := t.get(func(o *TrayOptions) any { return o.Title })
	b.ReportAllocs()
	for b.Loop() {
		if v, _ := get(); v != "App" {
			b.Fatal(v)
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

// FuzzMenuRequests feeds arbitrary ids, depths and property names, as an
// untrusted tray host could send them, to the menu handlers.
func FuzzMenuRequests(f *testing.F) {
	f.Add(int32(0), int32(-1), "label", "clicked")
	f.Add(int32(-5), int32(1<<30), "", "")
	f.Fuzz(func(t *testing.T, id, depth int32, name, event string) {
		m := newDBusMenu(bigMenu(5), func(string) {})
		m.layout(id, depth, []string{name})
		m.groupProps([]int32{id, 0, 1}, []string{name})
		m.event(id, event)
	})
}

func TestFileURIPath(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"file:///tmp/a.txt", "/tmp/a.txt", true},
		{"file:///tmp/caf%C3%A9%20%E2%9C%93.txt", "/tmp/café ✓.txt", true},
		{"file://localhost/tmp/a", "/tmp/a", true},
		{"file://remote/tmp/a", "", false},
		{"https://example.org/a", "", false},
		{"file:", "", false},
		{"file:///tmp/%zz", "", false},
	} {
		got, ok := FileURIPath(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("FileURIPath(%q) = %q, %v", c.in, got, ok)
		}
	}
}

func TestValidateURL(t *testing.T) {
	good := []string{"https://example.org/a%20b?q=1#f", "http://example.org", "HTTPS://Example.org", "mailto:a@example.org", "tel:+15551234"}
	bad := []string{"", " ", "ftp://example.org/f", "file:///etc/passwd", "javascript:alert(1)", "data:text/plain,x", "ssh://h", "example.org",
		"example.org:8080", "/tmp/x", "//example.org", "http://", ":", "http://exa mple.org", "not a url", "mailto:", "tel:"}
	for _, s := range good {
		if err := ValidateURL(s); err != nil {
			t.Errorf("ValidateURL(%q) = %v", s, err)
		}
	}
	for _, s := range bad {
		if err := ValidateURL(s); err == nil {
			t.Errorf("ValidateURL(%q) accepted", s)
		}
	}
}
