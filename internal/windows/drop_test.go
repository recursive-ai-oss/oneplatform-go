//go:build windows

package windows

import (
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The drop of a drag accepted as a move answers with what the program did,
// while the program calls back into the backend from its own goroutine.
func TestDropWaitsForTheProgram(t *testing.T) {
	old := dropWait
	dropWait = 500 * time.Millisecond
	t.Cleanup(func() { dropWait = old })
	r := newRig(t)
	b := r.b.(*be)
	w, err := b.NewWindow(backend.WindowSpec{ID: 1, Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	text := w32.NewDataObject([]uint16{w32.CF_UNICODETEXT}, map[uint16][]byte{w32.CF_UNICODETEXT: {'h', 0, 0, 0}})
	t.Cleanup(func() { w32.Release(uintptr(text)) })

	for _, c := range []struct {
		name string
		do   func(event.DragOffer)
		want event.DragAction
	}{
		{"moved", func(o event.DragOffer) { o.Finish(event.DragMove) }, event.DragMove},
		{"ignored", func(o event.DragOffer) { o.Finish(event.DragNone) }, event.DragNone},
		{"copied", func(o event.DragOffer) { o.Finish(event.DragCopy) }, event.DragCopy},
		{"never finished", func(event.DragOffer) {}, event.DragNone},
	} {
		r.clear()
		target := &dropTarget{w: w.(*win)}
		got := make(chan uint32, 1)
		all := uint32(event.DragCopy | event.DragMove)
		b.post(func() {
			target.DragEnter(text, 0, 0, 0, all)
			target.drag.Answer(event.DragMove)
			got <- target.Drop(text, 0, 0, 0, all)
		})
		var drop event.Drop
		r.pumpUntil(t, func(evs []event.Event) bool {
			for _, e := range evs {
				if d, ok := e.(event.Drop); ok {
					drop = d
					return true
				}
			}
			return false
		})
		if drop.Offer == nil {
			t.Fatalf("%s: no drop", c.name)
		}
		// A call that needs the waiting thread.
		if !b.do(func() {}) {
			t.Fatalf("%s: the call failed", c.name)
		}
		c.do(drop.Offer)
		select {
		case a := <-got:
			if event.DragAction(a) != c.want {
				t.Errorf("%s: %v, want %v", c.name, event.DragAction(a), c.want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: the drop did not return", c.name)
		}
	}
}
