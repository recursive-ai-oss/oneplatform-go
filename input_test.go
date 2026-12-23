package oneplatform_test

import (
	"errors"
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

func headless(t *testing.T, opts ...oneplatform.Option) (*oneplatform.App, *oneplatform.Window) {
	t.Helper()
	app, err := oneplatform.New(append([]oneplatform.Option{oneplatform.WithBackend(oneplatform.BackendHeadless)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	w, err := app.NewWindow(oneplatform.WithSize(400, 300))
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, ok := app.Next(); !ok { // the size a window starts with
			break
		}
	}
	return app, w
}

func drain(app *oneplatform.App) []event.Event {
	var out []event.Event
	for {
		e, ok := app.Next()
		if !ok {
			return out
		}
		out = append(out, e)
	}
}

func TestTouchEmulationOrder(t *testing.T) {
	app, w := headless(t)
	app.Injector().TouchDown(w, 1, 10, 20)
	app.Injector().TouchUp(w, 1, 10, 20)
	var kinds []string
	for _, e := range drain(app) {
		kinds = append(kinds, e.Kind())
	}
	want := []string{"touch", "pointer-move", "pointer-button", "touch", "pointer-move", "pointer-button"}
	if len(kinds) != len(want) {
		t.Fatalf("got %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("got %v, want %v", kinds, want)
		}
	}
}

func TestTouchEmulationOff(t *testing.T) {
	app, w := headless(t, oneplatform.WithTouchEmulation(false))
	app.Injector().TouchDown(w, 1, 10, 20)
	if n := len(drain(app)); n != 1 {
		t.Fatalf("%d events, want only the touch", n)
	}
}

func TestInputStateAndEdges(t *testing.T) {
	app, w := headless(t)
	inj := app.Injector()
	inj.Key(w, keys.KeyLeftControl, true)
	inj.Key(w, keys.KeyK, true)
	inj.PointerMove(w, 40, 50)
	inj.PointerButton(w, event.ButtonLeft, true)
	inj.PointerButton(w, event.ButtonLeft, false)
	in := app.Input()
	if !in.KeyDown(keys.KeyK) || in.Modifiers()&keys.Control == 0 {
		t.Fatalf("held keys wrong: K=%v mods=%v", in.KeyDown(keys.KeyK), in.Modifiers())
	}
	if n := len(in.PointerEdges()); n != 3 {
		t.Fatalf("%d edges, want move, down, up", n)
	}
	in.EndFrame()
	if len(in.PointerEdges()) != 0 {
		t.Fatal("EndFrame kept edges")
	}
}

func TestAppClosed(t *testing.T) {
	app, w := headless(t)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	if !w.Closed() {
		t.Fatal("window open after Close")
	}
	if _, err := app.NewWindow(); !errors.Is(err, oneplatform.ErrClosed) {
		t.Fatalf("NewWindow after Close: %v", err)
	}
	if err := app.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestErrorsMatchPlatform(t *testing.T) {
	for _, err := range []error{oneplatform.ErrUnsupported, oneplatform.ErrClosed, oneplatform.ErrNoDisplay,
		&oneplatform.KeepAboveUnavailableError{Message: "m"}, &oneplatform.TextInputUnavailableError{Capability: "c", Expected: "e"}} {
		if !errors.Is(err, oneplatform.ErrPlatform) {
			t.Errorf("%v does not match ErrPlatform", err)
		}
	}
	var mc *oneplatform.MobileCapabilityError
	if !errors.As(&oneplatform.TextInputUnavailableError{Capability: "c", Expected: "e"}, &mc) {
		t.Error("TextInputUnavailableError is not a MobileCapabilityError")
	}
}

func TestInsets(t *testing.T) {
	if got := oneplatform.ScrollToReveal(700, 800, 300, 10); got != 210 {
		t.Fatalf("scroll %d", got)
	}
	if r := oneplatform.RemainingArea(100, 100, oneplatform.Insets{Left: 80, Right: 80, Bottom: 120}); r.Width != 0 || r.Height != 0 {
		t.Fatalf("remaining %+v", r)
	}
}
