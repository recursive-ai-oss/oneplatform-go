package oneplatform

import (
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

// PointerEdge is one press, move, release or cancel of a pointer or touch
// contact within a frame; see [Input.PointerEdges].
type PointerEdge struct {
	// Phase is the edge's kind: event.TouchDown, TouchMove, TouchUp or TouchCancel.
	Phase event.TouchPhase
	// TouchID is the contact, 0 for the mouse.
	TouchID int
	Button  event.Button
	X, Y    float32
	// FromTouch is true when emulation made a mouse edge from a touch.
	FromTouch bool
}

// maxEdges bounds the edges kept per frame; further ones are counted in
// DroppedPointerEdges.
const maxEdges = 256

// Input is what is held right now: keys, buttons, the pointer and touch
// contacts. It is updated as events are delivered to the app.
type Input struct {
	down        map[keys.Key]bool
	mods        keys.Modifiers
	buttons     map[event.Button]bool
	px, py      float32
	touches     map[int][2]float32
	edges       []PointerEdge
	dropped     int
	fromTouch   bool
	touchBuffer int
}

func newInput() *Input {
	return &Input{down: map[keys.Key]bool{}, buttons: map[event.Button]bool{}, touches: map[int][2]float32{}}
}

// KeyDown reports whether the key is held.
func (in *Input) KeyDown(k keys.Key) bool { return in.down[k] }

// ButtonDown reports whether the mouse button is held.
func (in *Input) ButtonDown(b event.Button) bool { return in.buttons[b] }

// Modifiers returns the modifiers held after the latest key event.
func (in *Input) Modifiers() keys.Modifiers { return in.mods }

// Pointer returns the pointer position in the focused window's content area.
func (in *Input) Pointer() (x, y float32) { return in.px, in.py }

// PointerEmulatedFromTouch reports whether the pointer position and left
// button currently come from the first touch contact.
func (in *Input) PointerEmulatedFromTouch() bool { return in.fromTouch }

// TouchCount returns the number of contacts down.
func (in *Input) TouchCount() int { return len(in.touches) }

// Touch returns a contact's position.
func (in *Input) Touch(id int) (x, y float32, ok bool) {
	p, ok := in.touches[id]
	return p[0], p[1], ok
}

// PointerEdges returns the pointer edges since the last [Input.EndFrame], so
// a press shorter than a frame still shows. At most 256 are kept.
func (in *Input) PointerEdges() []PointerEdge { return in.edges }

// DroppedPointerEdges counts edges beyond the limit since the last EndFrame.
func (in *Input) DroppedPointerEdges() int { return in.dropped }

// EndFrame clears the pointer edges; call it once per frame after reading
// them.
func (in *Input) EndFrame() { in.edges = in.edges[:0]; in.dropped = 0 }

func (in *Input) edge(e PointerEdge) {
	if len(in.edges) >= maxEdges {
		in.dropped++
		return
	}
	in.edges = append(in.edges, e)
}

func (in *Input) reset() {
	*in = *newInput()
}

// observe updates the state from one event.
func (in *Input) observe(ev event.Event) {
	switch e := ev.(type) {
	case event.Key:
		if e.Down {
			in.down[e.Key] = true
		} else {
			delete(in.down, e.Key)
		}
		in.mods = e.Modifiers
	case event.PointerMove:
		in.px, in.py = e.X, e.Y
		in.edge(PointerEdge{Phase: event.TouchMove, X: e.X, Y: e.Y, FromTouch: in.fromTouch && e.Pointer == event.PointerTouch})
	case event.PointerButton:
		if e.Down {
			in.buttons[e.Button] = true
		} else {
			delete(in.buttons, e.Button)
		}
		ph := event.TouchUp
		if e.Down {
			ph = event.TouchDown
		}
		in.px, in.py = e.X, e.Y
		in.edge(PointerEdge{Phase: ph, Button: e.Button, X: e.X, Y: e.Y, FromTouch: in.fromTouch})
	case event.Touch:
		switch e.Phase {
		case event.TouchDown, event.TouchMove:
			in.touches[e.ID] = [2]float32{e.X, e.Y}
		default:
			delete(in.touches, e.ID)
		}
	case event.Focus:
		if !e.Focused {
			clear(in.down)
			in.mods = 0
		}
	}
}
