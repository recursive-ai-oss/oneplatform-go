package oneplatform_test

import (
	"errors"
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func TestStartDragHeadless(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, err := app.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	data := oneplatform.DragData{Text: "hi", URLs: []string{"https://example.org/"}}
	if err := w.StartDrag(data, event.DragCopy); !errors.Is(err, oneplatform.ErrNoButtonHeld) {
		t.Fatal(err)
	}
	inj := app.Injector()
	inj.PointerButton(w, event.ButtonLeft, true)
	for _, bad := range []oneplatform.DragData{{}, {Files: []string{"relative"}}, {URLs: []string{"a\nb:"}}, {Custom: map[string][]byte{"text/html": nil}}} {
		if err := w.StartDrag(bad, event.DragCopy); !errors.Is(err, oneplatform.ErrInvalidDrag) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if err := w.StartDrag(data, event.DragCopy); err != nil {
		t.Fatal(err)
	}
	if err := w.StartDrag(data, event.DragCopy); !errors.Is(err, oneplatform.ErrDragInProgress) {
		t.Fatal(err)
	}
	got, allowed, ok := inj.StartedDrag(w)
	if !ok || allowed != event.DragCopy || string(got["text/uri-list"]) != "https://example.org/\r\n" || string(got["text/plain;charset=utf-8"]) != "hi" {
		t.Fatal(got, allowed, ok)
	}
	for _, ok := app.Next(); ok; _, ok = app.Next() {
	}
	if !inj.CompleteDrag(w, event.DragCopy) || inj.CompleteDrag(w, event.DragCopy) {
		t.Fatal("complete")
	}
	up, _ := app.Next()
	done, _ := app.Next()
	if b, ok := up.(event.PointerButton); !ok || b.Down || app.Input().ButtonDown(event.ButtonLeft) {
		t.Fatalf("no release: %+v", up)
	}
	if d, ok := done.(event.DragDone); !ok || d.Action != event.DragCopy {
		t.Fatalf("%+v", done)
	}
	// Cancelling posts the end too.
	inj.PointerButton(w, event.ButtonLeft, true)
	if err := w.StartDrag(data, event.DragMove); err != nil {
		t.Fatal(err)
	}
	for _, ok := app.Next(); ok; _, ok = app.Next() {
	}
	w.CancelDrag()
	app.Next()
	if e, _ := app.Next(); e == nil || e.(event.DragDone).Action != event.DragNone {
		t.Fatalf("%+v", e)
	}
}
