package atspi

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
)

// fakeProvider is a small mutable tree.
type fakeProvider struct {
	mu        sync.Mutex
	nodes     map[a11y.NodeID]a11y.Node
	performed []string
}

func (p *fakeProvider) Root() a11y.NodeID { return 1 }
func (p *fakeProvider) Node(id a11y.NodeID) (a11y.Node, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, ok := p.nodes[id]
	return n, ok
}
func (p *fakeProvider) Focused() a11y.NodeID { return 0 }
func (p *fakeProvider) HitTest(x, y float64) a11y.NodeID {
	if x < 80 && y < 24 {
		return 2
	}
	return 1
}
func (p *fakeProvider) Perform(id a11y.NodeID, a a11y.Action, args a11y.ActionArgs) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.performed = append(p.performed, id2s(id)+":"+a.String()+":"+args.Text)
	return true
}
func (p *fakeProvider) set(n a11y.Node) { p.mu.Lock(); p.nodes[n.ID] = n; p.mu.Unlock() }

func id2s(id a11y.NodeID) string { return strings.TrimSpace(string(nodePath(id))[len(nodePathBase):]) }

func newProvider() *fakeProvider {
	return &fakeProvider{nodes: map[a11y.NodeID]a11y.Node{
		1: {ID: 1, Role: a11y.RoleGroup, Children: []a11y.NodeID{2, 3, 4}, Bounds: a11y.Rect{Width: 400, Height: 300}},
		2: {ID: 2, Parent: 1, Role: a11y.RoleButton, Name: "OK", Actions: []a11y.Action{a11y.ActionPress}, Bounds: a11y.Rect{Width: 80, Height: 24}},
		3: {ID: 3, Parent: 1, Role: a11y.RoleSlider, Name: "Volume", Number: a11y.Float(5), Maximum: 10},
		4: {ID: 4, Parent: 1, Role: a11y.RoleTextField, Name: "Name", Text: "hello world. Bye", SelectionStart: 0, SelectionEnd: 5},
	}}
}

// busFixture is a private bus with a stand-in registry that accepts Embed.
type busFixture struct {
	addr   string
	client *dbus.Conn
}

func startBus(t testing.TB) *busFixture {
	t.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "bus.conf")
	sock := filepath.Join(dir, "bus.sock")
	conf := `<busconfig><type>session</type><listen>unix:path=` + sock + `</listen><auth>EXTERNAL</auth>` +
		`<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`
	if err := os.WriteFile(cfg, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "--config-file="+cfg, "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	addr = strings.TrimSpace(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reg, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	if _, err := reg.RequestName(ctx, registryName, 0); err != nil {
		t.Fatal(err)
	}
	err = reg.Export(pathRoot, dbus.Interface{Name: ifSocket, Methods: []dbus.Method{{
		Name: "Embed", In: []dbus.Arg{arg("plug", "(so)")}, Out: []dbus.Arg{arg("", "(so)")},
		Handler: func(*dbus.Message) ([]any, error) { return []any{ref{registryName, pathRoot}.wire()}, nil },
	}}})
	if err != nil {
		t.Fatal(err)
	}
	cl, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	return &busFixture{addr: addr, client: cl}
}

func call(t testing.TB, c *dbus.Conn, r ref, method string, args ...any) *dbus.Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m, err := c.Object(r.name, r.path).Call(ctx, method, args...)
	if err != nil {
		t.Fatalf("%s %s: %v", r.path, method, err)
	}
	return m
}

func attach(t *testing.T, f *busFixture, p a11y.Provider) *Bridge {
	t.Helper()
	b, err := Attach(context.Background(), p, WithBusAddress(f.addr), WithTitle("Test"), WithAlwaysRegister())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if !b.Active() {
		t.Fatalf("bridge is not active: %v", b.Err())
	}
	return b
}

func TestTreeAndInterfaces(t *testing.T) {
	f := startBus(t)
	p := newProvider()
	b := attach(t, f, p)
	app := ref{b.conn.UniqueName(), pathRoot}
	var kids []struct {
		N string
		P dbus.ObjectPath
	}
	if err := call(t, f.client, app, ifAccessible+".GetChildren").Store(&kids); err != nil || len(kids) != 1 {
		t.Fatalf("application children = %v, %v", kids, err)
	}
	frame := ref{kids[0].N, kids[0].P}
	var name string
	call(t, f.client, frame, "org.freedesktop.DBus.Properties.Get", ifAccessible, "Name").Store(&dbus.Variant{})
	_ = name
	call(t, f.client, frame, ifAccessible+".GetChildren").Store(&kids)
	root := ref{kids[0].N, kids[0].P}
	var role string
	call(t, f.client, root, ifAccessible+".GetRoleName").Store(&role)
	if role != "document web" {
		t.Errorf("root role = %q, want document web", role)
	}
	call(t, f.client, root, ifAccessible+".GetChildren").Store(&kids)
	if len(kids) != 3 {
		t.Fatalf("root has %d children", len(kids))
	}
	want := []struct {
		role   string
		ifaces []string
	}{
		{"push button", []string{ifAccessible, ifComponent, ifAction}},
		{"slider", []string{ifAccessible, ifComponent, ifValue}},
		{"entry", []string{ifAccessible, ifComponent, ifText, ifEditable}},
	}
	for i, k := range kids {
		r := ref{k.N, k.P}
		call(t, f.client, r, ifAccessible+".GetRoleName").Store(&role)
		var ifs []string
		call(t, f.client, r, ifAccessible+".GetInterfaces").Store(&ifs)
		if role != want[i].role || strings.Join(ifs, ",") != strings.Join(want[i].ifaces, ",") {
			t.Errorf("child %d = %q %v, want %q %v", i, role, ifs, want[i].role, want[i].ifaces)
		}
	}
	// Action reaches the provider.
	var done bool
	call(t, f.client, ref{kids[0].N, kids[0].P}, ifAction+".DoAction", int32(0)).Store(&done)
	p.mu.Lock()
	perf := append([]string{}, p.performed...)
	p.mu.Unlock()
	if !done || len(perf) != 1 || !strings.HasSuffix(perf[0], "Press:") {
		t.Errorf("performed = %v (done %v)", perf, done)
	}
	// Text navigation.
	var s struct {
		S    string
		A, B int32
	}
	call(t, f.client, ref{kids[2].N, kids[2].P}, ifText+".GetStringAtOffset", int32(7), uint32(granWord)).Store(&s)
	if s.S != "world" || s.A != 6 {
		t.Errorf("word at 7 = %+v", s)
	}
	// Hit test through Component.
	var hit struct {
		N string
		P dbus.ObjectPath
	}
	call(t, f.client, frame, ifComponent+".GetAccessibleAtPoint", int32(10), int32(10), uint32(1)).Store(&hit)
	if hit.P != nodePath(2) {
		t.Errorf("hit = %v", hit.P)
	}
}

func TestEvents(t *testing.T) {
	f := startBus(t)
	p := newProvider()
	b := attach(t, f, p)
	got := make(chan *dbus.Message, 16)
	ctx := context.Background()
	if _, err := f.client.Subscribe(ctx, dbus.MatchRule{Interface: ifEventObj}, func(m *dbus.Message) { got <- m }); err != nil {
		t.Fatal(err)
	}
	n, _ := p.Node(2)
	n.Name = "Cancel"
	n.States = a11y.StateChecked
	p.set(n)
	b.Notify(a11y.Notification{Kind: a11y.NotifyName, Node: 2})
	b.Notify(a11y.Notification{Kind: a11y.NotifyStates, Node: 2})
	b.Notify(a11y.Notification{Kind: a11y.NotifyAnnounce, Text: "Saved", Priority: a11y.PriorityAssertive})
	seen := map[string]bool{}
	deadline := time.After(5 * time.Second)
	for !(seen["PropertyChange:accessible-name"] && seen["StateChanged:checked"] && seen["Announcement:"]) {
		select {
		case m := <-got:
			detail, _ := m.Body[0].(string)
			seen[m.Member+":"+detail] = true
		case <-deadline:
			t.Fatalf("events seen: %v", seen)
		}
	}
	for _, k := range []string{"PropertyChange:accessible-name", "StateChanged:checked", "Announcement:"} {
		if !seen[k] {
			t.Errorf("missing %s in %v", k, seen)
		}
	}
}

func TestInactiveBridgeSendsNothing(t *testing.T) {
	f := startBus(t)
	// The session bus has no org.a11y.Status, so assistive technology is not wanted.
	b, err := Attach(context.Background(), newProvider(), WithBusAddress(f.addr), WithSessionBusAddress(f.addr))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.Notify(a11y.Notification{Kind: a11y.NotifyFocus, Node: 2}) // must not panic or export
	b.mu.Lock()
	n := len(b.exported)
	b.mu.Unlock()
	if n != 0 || b.Active() {
		t.Errorf("exported %d nodes, active %v", n, b.Active())
	}
}

func TestUnavailableWithoutBus(t *testing.T) {
	_, err := Attach(context.Background(), newProvider(), WithBusAddress("unix:path=/nonexistent/bus"))
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err = %v", err)
	}
}

func TestTextUnit(t *testing.T) {
	text := []rune("Hello, world. Two  words\nnext line")
	cases := []struct {
		off  int
		gran uint32
		want string
	}{
		{0, granChar, "H"},
		{1, granWord, "Hello"},
		{5, granWord, ", "},
		{7, granWord, "world"},
		{3, granSentence, "Hello, world. "},
		{20, granLine, "Hello, world. Two  words\n"},
		{26, granParagraph, "next line"},
	}
	for _, c := range cases {
		s, e, ok := textUnit(text, c.off, c.gran)
		if !ok || string(text[s:e]) != c.want {
			t.Errorf("unit(%d,%d) = %q, %v; want %q", c.off, c.gran, string(text[s:e]), ok, c.want)
		}
	}
	if _, _, ok := textUnit(text, -1, granWord); ok {
		t.Error("negative offset accepted")
	}
	if _, _, ok := textUnit(text, 3, 99); ok {
		t.Error("unknown granularity accepted")
	}
}

func TestStatesAndRoles(t *testing.T) {
	n := a11y.Node{Role: a11y.RoleCheckBox, States: a11y.StateChecked | a11y.StateDisabled}
	b := stateBits(&n, false)
	if b&bit(stChecked) == 0 || b&bit(stEnabled) != 0 || b&bit(stCheckable) == 0 {
		t.Errorf("states %b", b)
	}
	for _, r := range a11y.Roles() {
		n := a11y.Node{Role: r}
		if ri := roleOf(&n); ri.name == "" || ri.aria == "" {
			t.Errorf("role %v unmapped", r)
		}
	}
}

func BenchmarkTreeExport1000(b *testing.B) {
	f := startBus(b)
	p := &fakeProvider{nodes: map[a11y.NodeID]a11y.Node{}}
	kids := make([]a11y.NodeID, 0, 999)
	for i := 2; i <= 1000; i++ {
		kids = append(kids, a11y.NodeID(i))
		p.nodes[a11y.NodeID(i)] = a11y.Node{ID: a11y.NodeID(i), Parent: 1, Role: a11y.RoleButton, Name: "b", Actions: []a11y.Action{a11y.ActionPress}}
	}
	p.nodes[1] = a11y.Node{ID: 1, Role: a11y.RoleGroup, Children: kids}
	br, err := Attach(context.Background(), p, WithBusAddress(f.addr), WithAlwaysRegister())
	if err != nil {
		b.Fatal(err)
	}
	defer br.Close()
	root := br.refOf(1)
	b.ReportAllocs()
	for b.Loop() {
		m := call(b, f.client, root, ifAccessible+".GetChildren")
		var out []struct {
			N string
			P dbus.ObjectPath
		}
		if err := m.Store(&out); err != nil || len(out) != 999 {
			b.Fatalf("children %d %v", len(out), err)
		}
	}
}

func BenchmarkNotify(b *testing.B) {
	f := startBus(b)
	br, err := Attach(context.Background(), newProvider(), WithBusAddress(f.addr), WithAlwaysRegister())
	if err != nil {
		b.Fatal(err)
	}
	defer br.Close()
	b.ReportAllocs()
	for b.Loop() {
		br.Notify(a11y.Notification{Kind: a11y.NotifyName, Node: 2})
	}
}

// FuzzTextUnit checks the text navigator never panics and returns ranges
// inside the text.
func FuzzTextUnit(f *testing.F) {
	f.Add("Hello, world. Bye\nline", 3, uint32(1))
	f.Add("", 0, uint32(3))
	f.Fuzz(func(t *testing.T, s string, off int, g uint32) {
		r := []rune(s)
		a, b, ok := textUnit(r, off, g)
		if ok && (a < 0 || b < a || b > len(r)) {
			t.Fatalf("range %d..%d outside %d", a, b, len(r))
		}
	})
}

// FuzzCallArguments feeds arbitrary wire messages to the Text, Action, Value,
// EditableText and Component handlers of a node: a malformed call must be an
// error reply, never a panic or hang.
func FuzzCallArguments(f *testing.F) {
	fix := startBus(f)
	b, err := Attach(context.Background(), newProvider(), WithBusAddress(fix.addr), WithAlwaysRegister())
	if err != nil {
		f.Fatal(err)
	}
	defer b.Close()
	o := b.nodeObj(4)
	ifs := []dbus.Interface{b.accessible(o), b.component(o), b.actionIface(4), b.valueIface(4), b.textIface(4), b.editableIface(4)}
	for _, m := range []*dbus.Message{
		dbus.NewMethodCall("", nodePath(4), ifText, "GetStringAtOffset", int32(3), uint32(1)),
		dbus.NewMethodCall("", nodePath(4), ifText, "GetText", int32(-5), int32(1<<30)),
		dbus.NewMethodCall("", nodePath(4), ifEditable, "InsertText", int32(2), "xy", int32(-1)),
	} {
		m.Serial = 1
		if raw, err := m.Marshal(); err == nil {
			f.Add(raw)
		}
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		m, err := dbus.Unmarshal(raw)
		if err != nil || m.Type != dbus.TypeMethodCall {
			return
		}
		for _, in := range ifs {
			if in.Name != m.Interface {
				continue
			}
			for _, meth := range in.Methods {
				if meth.Name != m.Member {
					continue
				}
				var sig dbus.Signature
				for _, a := range meth.In {
					sig += a.Signature
				}
				if sig == m.Signature {
					_, _ = meth.Handler(m)
				}
			}
		}
	})
}
