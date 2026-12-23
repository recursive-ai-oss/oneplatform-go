package oneplatform

import (
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
)

type asKind struct {
	backend.Backend
	kind backend.Kind
}

func (a asKind) Kind() backend.Kind { return a.kind }

func TestContextMenuGesturePerSystem(t *testing.T) {
	app, err := New(WithBackend(BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	be := app.be
	defer func() { app.be = be }()
	click := func(b event.Button, m keys.Modifiers) (at []string) {
		for _, down := range []bool{true, false} {
			for _, ok := app.Next(); ok; _, ok = app.Next() {
			}
			app.deliver(event.PointerButton{Button: b, Down: down, Modifiers: m})
			for ev, ok := app.Next(); ok; ev, ok = app.Next() {
				if _, ok := ev.(event.ContextMenuRequested); ok {
					at = append(at, map[bool]string{true: "down", false: "up"}[down])
				}
			}
		}
		return at
	}
	for _, c := range []struct {
		kind backend.Kind
		b    event.Button
		m    keys.Modifiers
		want string
	}{
		{backend.Win32, event.ButtonRight, 0, "[up]"},
		{backend.X11, event.ButtonRight, 0, "[down]"},
		{backend.Wayland, event.ButtonLeft, keys.Control, "[]"},
		{backend.Cocoa, event.ButtonRight, 0, "[down]"},
		{backend.Cocoa, event.ButtonLeft, keys.Control, "[down]"},
		{backend.Cocoa, event.ButtonLeft, 0, "[]"},
	} {
		app.be = asKind{be, c.kind}
		if got := fmt.Sprint(click(c.b, c.m)); got != c.want {
			t.Errorf("%v button %v modifiers %v: %s, want %s", c.kind, c.b, c.m, got, c.want)
		}
	}
}
