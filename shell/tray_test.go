package shell_test

import (
	"image"
	"image/color"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/shell"
)

// fakeWatcher owns org.kde.StatusNotifierWatcher and records registrations.
func fakeWatcher(t testing.TB, addr string) chan string {
	t.Helper()
	c := dial(t, addr)
	got := make(chan string, 8)
	err := c.Export("/StatusNotifierWatcher", dbus.Interface{
		Name: "org.kde.StatusNotifierWatcher",
		Methods: []dbus.Method{{Name: "RegisterStatusNotifierItem", In: []dbus.Arg{{Signature: "s"}}, Handler: func(m *dbus.Message) ([]any, error) {
			var s string
			m.Store(&s)
			got <- m.Sender + "|" + s
			return nil, nil
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := c.RequestName(ctx5(t), "org.kde.StatusNotifierWatcher", 0); err != nil || r != dbus.NamePrimaryOwner {
		t.Fatalf("watcher name: %v %v", r, err)
	}
	return got
}

func TestTrayWithoutWatcherIsUnavailable(t *testing.T) {
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(startBus(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.NewTray(ctx5(t), shell.TrayOptions{ID: "x", Title: "X"})
	var ue *shell.UnavailableError
	if !asErr(err, &ue) || !isErr(err, shell.ErrUnavailable) {
		t.Fatalf("NewTray = %v, want an unavailable error", err)
	}
	if want := "StatusNotifierWatcher"; !contains(err.Error(), want) {
		t.Fatalf("message %q does not name %s", err, want)
	}
}

// Choose runs a menu item by its labels, as a click at the host would, and
// refuses what a person could not click.
func TestTrayChoose(t *testing.T) {
	addr := startBus(t)
	fakeWatcher(t, addr)
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tr, err := d.NewTray(ctx5(t), shell.TrayOptions{ID: "app", Menu: []menu.Item{{ID: "off", Label: "Off", Disabled: true},
		{ID: "sub", Label: "More", Children: []menu.Item{{ID: "kid", Label: "Kid & co"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range [][]string{{"Off"}, {"More"}, {"Missing"}, {"More", "Kid"}} {
		if tr.Choose(path...) {
			t.Errorf("Choose(%q) = true", path)
		}
	}
	if !tr.Choose("More", "Kid & co") {
		t.Fatal("the submenu item was not chosen")
	}
	select {
	case ev := <-tr.Events():
		if ev.Kind != shell.TrayEventMenuItem || ev.ItemID != "kid" {
			t.Errorf("event %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
	if got := d.Trays(); len(got) != 1 || got[0] != tr || tr.Closed() {
		t.Errorf("Trays = %v", got)
	}
	tr.Close()
	if !tr.Closed() || tr.Choose("More", "Kid & co") {
		t.Error("a closed tray still answers")
	}
}

func TestTrayItemMenuAndEvents(t *testing.T) {
	addr := startBus(t)
	reg := fakeWatcher(t, addr)
	d, err := shell.Open(ctx5(t), shell.WithBusAddress(addr))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	icon := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	icon.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	tr, err := d.NewTray(ctx5(t), shell.TrayOptions{ID: "app", Title: "App", IconName: "dialog-information", Icons: []image.Image{icon},
		Tooltip: shell.Tooltip{Title: "T", Text: "B"},
		Menu: []menu.Item{{ID: "a", Label: "snake_case"}, {Kind: menu.Separator},
			{ID: "c", Label: "Check", Kind: menu.Check, Checked: true, Shortcut: "Ctrl+Shift+S"},
			{ID: "sub", Label: "Sub", Children: []menu.Item{{ID: "kid", Label: "Kid"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	var sender, name string
	select {
	case s := <-reg:
		for i := range s {
			if s[i] == '|' {
				sender, name = s[:i], s[i+1:]
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("item did not register")
	}
	host := dial(t, addr)
	obj := host.Object(name, "/StatusNotifierItem")
	props := func() map[string]dbus.Variant {
		r, err := obj.Call(ctx5(t), "org.freedesktop.DBus.Properties.GetAll", "org.kde.StatusNotifierItem")
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]dbus.Variant
		if err := r.Store(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	p := props()
	if p["Id"].Value != "app" || p["IconName"].Value != "dialog-information" || p["Status"].Value != "Active" {
		t.Fatalf("properties: %v", p)
	}
	_ = sender
	// The pixmap is ARGB with alpha first.
	px, _ := p["IconPixmap"].Value.([]any)
	if len(px) != 1 {
		t.Fatalf("IconPixmap = %#v", p["IconPixmap"])
	}
	if st, _ := px[0].(dbus.Struct); len(st) != 3 || string(st[2].([]byte)) != "\x80\xff\x00\x00" {
		t.Fatalf("pixmap %#v", px[0])
	}

	// Layout.
	menu := host.Object(name, "/MenuBar")
	r, err := menu.Call(ctx5(t), "com.canonical.dbusmenu.GetLayout", int32(0), int32(-1), []string{})
	if err != nil {
		t.Fatal(err)
	}
	var rev uint32
	var root layoutNode
	if err := r.Store(&rev, &root); err != nil {
		t.Fatal(err)
	}
	if len(root.Children) != 4 {
		t.Fatalf("root has %d children", len(root.Children))
	}
	id, fprops, _ := nodeOf(t, root.Children[0])
	if lab := variantOf(fprops["label"]); lab != "snake__case" {
		t.Fatalf("label = %q", lab)
	}
	// Click an item.
	if _, err := menu.Call(ctx5(t), "com.canonical.dbusmenu.Event", id, "clicked", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)); err != nil {
		t.Fatal(err)
	}
	ev := <-tr.Events()
	if ev.Kind != shell.TrayEventMenuItem || ev.ItemID != "a" {
		t.Fatalf("event %+v", ev)
	}
	// An unknown id is an error reply, not a hang.
	if _, err := menu.Call(ctx5(t), "com.canonical.dbusmenu.Event", int32(9999), "clicked", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)); err == nil {
		t.Fatal("Event on an unknown id succeeded")
	}
	// Activate carries the position.
	if _, err := obj.Call(ctx5(t), "org.kde.StatusNotifierItem.Activate", int32(40), int32(50)); err != nil {
		t.Fatal(err)
	}
	if ev := <-tr.Events(); ev.Kind != shell.TrayEventActivate || ev.X != 40 || ev.Y != 50 {
		t.Fatalf("event %+v", ev)
	}
	// A status change reaches the property and the signal.
	sub, err := host.Subscribe(ctx5(t), dbus.MatchRule{Interface: "org.kde.StatusNotifierItem", Member: "NewStatus"}, func(*dbus.Message) {})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close(ctx5(t))
	tr.SetStatus(shell.TrayNeedsAttention)
	if p := props(); p["Status"].Value != "NeedsAttention" {
		t.Fatalf("status %v", p["Status"])
	}
	// Closing unregisters: the name goes.
	tr.Close()
	if has, _ := host.NameHasOwner(ctx5(t), name); has {
		t.Fatal("item name still owned after Close")
	}
}
