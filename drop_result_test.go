package oneplatform_test

import (
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func TestInjectedDropResult(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, err := app.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetAcceptDrops(true); err != nil {
		t.Fatal(err)
	}
	inj := app.Injector()
	if !inj.DragEnter(w, oneplatform.DragData{Text: "t"}, event.DragCopy, 1, 1) {
		t.Fatal("refused")
	}
	var offer event.DragOffer
	for ev, ok := app.Next(); ok; ev, ok = app.Next() {
		if e, ok := ev.(event.DragEnter); ok {
			offer = e.Offer
		}
	}
	if offer == nil {
		t.Fatal("no DragEnter")
	}
	offer.Accept(event.DragCopy)
	inj.Drop(w, 1, 1)
	if a, done := inj.DropResult(w); done {
		t.Fatal("finished before Finish:", a)
	}
	offer.Finish(event.DragCopy)
	if a, done := inj.DropResult(w); !done || a != event.DragCopy {
		t.Fatal(a, done)
	}
}
