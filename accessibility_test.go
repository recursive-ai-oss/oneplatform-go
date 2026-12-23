package oneplatform

import (
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

type placed [4]float64

func (p *placed) SetGeometry(x, y, width, height float64) { *p = placed{x, y, width, height} }

// An accessibility bridge is told of the window's moves and new sizes.
func TestAccessibilityFollowsTheWindow(t *testing.T) {
	a, err := New(WithBackend(BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w, err := a.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []event.Event{event.Move{Target: event.Target{Window: w.id}}, event.Resize{Target: event.Target{Window: w.id}}} {
		var got placed
		w.placed = &got
		a.deliver(ev)
		width, height := w.Size()
		if got[2] != float64(width) || got[3] != float64(height) || width == 0 {
			t.Errorf("%T: told %v, the window is %dx%d", ev, got, width, height)
		}
	}
}
