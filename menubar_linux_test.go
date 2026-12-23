//go:build linux && !android

package oneplatform_test

import (
	"context"
	"errors"
	"testing"
	"time"

	op "recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/testbus"
	"recursiveai.org/go/oneplatform/menu"
)

func TestGlobalMenu(t *testing.T) {
	addr := testbus.Start(t)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a, err := op.New(op.WithBackend(op.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w, err := a.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	menus := []menu.Menu{{Title: "&File", Items: []menu.Item{{ID: "open", Label: "&Open"}}}}
	if err := w.SetMenuBar(menus); !errors.Is(err, op.ErrNoMenuHost) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("without a host: %v", err)
	}
	popup, err := a.NewPopup(w, op.Popup{Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if err := popup.ProbeMenuBar(); !errors.Is(err, op.ErrNoMenuAddress) {
		t.Fatalf("popup: %v", err)
	}

	host, err := dbus.Dial(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if _, err := host.RequestName(ctx, "com.canonical.AppMenu.Registrar", 0); err != nil {
		t.Fatal(err)
	}
	next := func(want func(event.Event) bool) {
		t.Helper()
		for e := range a.Events(ctx) {
			if want(e) {
				return
			}
		}
		t.Fatal("the event did not arrive")
	}
	next(func(e event.Event) bool { h, ok := e.(event.MenuHostChanged); return ok && h.Available })
	if err := w.SetMenuBar(menus); err != nil {
		t.Fatal(err)
	}
	service, path := w.AppMenu()
	if service == "" || path == "" || len(w.MenuBar()) != 1 {
		t.Fatalf("address %q %q, menus %v", service, path, w.MenuBar())
	}
	// The title is item 1 and Open item 2, in depth-first order.
	if _, err := host.Object(service, dbus.ObjectPath(path)).Call(ctx, "com.canonical.dbusmenu.Event",
		int32(2), "clicked", dbus.Variant{Sig: "i", Value: int32(0)}, uint32(0)); err != nil {
		t.Fatal(err)
	}
	next(func(e event.Event) bool { m, ok := e.(event.MenuChosen); return ok && m.ID == "open" })
	if !w.App().Injector().ChooseMenuBarItem(w, "File", "Open") {
		t.Fatal("not chosen")
	}
	next(func(e event.Event) bool { _, ok := e.(event.MenuChosen); return ok })

	// The host goes: the bar is withdrawn.
	if _, err := host.ReleaseName(ctx, "com.canonical.AppMenu.Registrar"); err != nil {
		t.Fatal(err)
	}
	next(func(e event.Event) bool { h, ok := e.(event.MenuHostChanged); return ok && !h.Available })
	if s, _ := w.AppMenu(); s != "" || w.MenuBar() != nil {
		t.Fatal("the bar is still there")
	}
}
