//go:build darwin && !ios && (amd64 || arm64)

package gamepad

import (
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// set is a float argument: the low half of its register.
func set(v float32) float64 { return math.Float64frombits(uint64(math.Float32bits(v))) }

// The framework makes controllers that no hardware stands behind and whose
// elements a program may set (+[GCController controllerWithExtendedGamepad]).
// They are not on its list, so the test hands the manager a list of its own:
// everything from the list on is what a real pad goes through.
func TestConstructedController(t *testing.T) {
	if err := ns.LoadFramework("GameController"); err != nil {
		t.Fatal(err)
	}
	var pad ns.ID
	ns.Pool(func() { pad = ns.Retain(ns.Send(ns.Class("GCController"), "controllerWithExtendedGamepad")) })
	if pad == 0 {
		t.Fatal("no constructed controller")
	}
	defer ns.Release(pad)

	var mu sync.Mutex
	var plugged []ns.ID
	plug := func(c ...ns.ID) { mu.Lock(); plugged = c; mu.Unlock() }
	m := &Manager{cfg: managerConfig{backlog: 64}, devs: map[PadID]*device{}, db: NewDatabase(Platform()), events: make(chan Event, 64)}
	m.startPolling(func() []ns.ID { mu.Lock(); defer mu.Unlock(); return slices.Clone(plugged) })
	defer m.Close()

	plug(pad)
	m.Rescan()
	pads := m.Pads()
	if len(pads) != 1 || !pads[0].Mapped || pads[0].CanRumble {
		t.Fatalf("pads %+v", pads)
	}
	id := pads[0].ID
	t.Logf("name %q", pads[0].Name)

	ns.Pool(func() {
		g := ns.Send(pad, "extendedGamepad")
		for _, name := range []string{"buttonA", "buttonY", "rightShoulder", "buttonMenu"} {
			ns.SendF(ns.Send(g, name), "setValue:", nil, set(1))
		}
		ns.SendF(ns.Send(g, "leftTrigger"), "setValue:", nil, set(0.5))
		ns.SendF(ns.Send(g, "leftThumbstick"), "setValueForXAxis:yAxis:", nil, set(0.25), set(1))
		ns.SendF(ns.Send(g, "dpad"), "setValueForXAxis:yAxis:", nil, set(-1), set(0))
	})
	m.Rescan()
	p, _ := m.Pad(id)
	for b := range NumButtons {
		want := b == South || b == North || b == RightShoulder || b == Start || b == DPadLeft
		if p.State.Down(b) != want {
			t.Errorf("%s held = %t", b, p.State.Down(b))
		}
	}
	for a, want := range [NumAxes]float64{LeftX: 0.25, LeftY: -1, LeftTrigger: 0.5} {
		if got := p.State.Axis(Axis(a)); math.Abs(got-want) > 0.01 {
			t.Errorf("%s = %v, want %v", Axis(a), got, want)
		}
	}
	if m.Rumble(id, 1, 1, time.Second) {
		t.Error("rumble reported")
	}

	plug()
	m.Rescan()
	if len(m.Pads()) != 0 {
		t.Error("the pad that went away is still there")
	}
	var first, last Event
	for n := 0; len(m.events) > 0; n++ {
		last = <-m.events
		if n == 0 {
			first = last
		}
	}
	if first.Kind != Connected || last.Kind != Disconnected {
		t.Errorf("events from %s to %s", first.Kind, last.Kind)
	}
}

// The system's own list, with whatever is plugged in.
func TestSystemPads(t *testing.T) {
	m, err := NewManager()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	m.Rescan()
	for _, p := range m.Pads() {
		t.Logf("pad %q", p.Name)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}
