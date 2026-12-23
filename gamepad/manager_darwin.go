//go:build darwin && !ios && (amd64 || arm64)

package gamepad

import (
	"math"
	"slices"
	"sync"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// The GameController framework
// (https://developer.apple.com/documentation/gamecontroller) is polled: its
// list of controllers says what is plugged in, and each controller's elements
// hold what the pad last sent.

const (
	pollConnected = 8 * time.Millisecond // about 125 Hz while a pad is plugged in
	pollScan      = 500 * time.Millisecond
	maxPads       = 16
)

type backend struct {
	stop   chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	list   func() []ns.ID // the controllers there are now
	pads   map[ns.ID]PadID
	closed bool
}

// controllers asks the framework for its list. Call inside a pool.
func controllers() []ns.ID {
	all := ns.Send(ns.Class("GCController"), "controllers")
	out := make([]ns.ID, 0, 4)
	for i := range min(ns.Send(all, "count"), maxPads) {
		out = append(out, ns.Send(all, "objectAtIndex:", i))
	}
	return out
}

func (m *Manager) startBackend() error {
	if ns.LoadFramework("GameController") != nil {
		return nil // no framework: no pads, as a machine with none
	}
	ns.Pool(func() {
		// Without this a program that is not in front reads nothing (macOS
		// 11.3 and later); other systems deliver pads whatever has the focus.
		class := ns.Class("GCController")
		if ns.Bool(class, "respondsToSelector:", ns.Sel("setShouldMonitorBackgroundEvents:")) {
			ns.Send(class, "setShouldMonitorBackgroundEvents:", 1)
		}
	})
	m.startPolling(controllers)
	return nil
}

// startPolling reads the controllers list answers, now and from then on.
func (m *Manager) startPolling(list func() []ns.ID) {
	b := &m.back
	b.stop, b.list, b.pads = make(chan struct{}), list, map[ns.ID]PadID{}
	m.pollOnce()
	b.wg.Add(1)
	go m.pollLoop()
}

func (m *Manager) stopBackend() error {
	b := &m.back
	if b.stop == nil {
		return nil
	}
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	close(b.stop)
	b.wg.Wait()
	for c := range b.pads {
		ns.Release(c)
	}
	return nil
}

// rescan looks now, without waiting for the next poll.
func (m *Manager) rescan() {
	if m.back.stop != nil {
		m.pollOnce()
	}
}

func (m *Manager) pollLoop() {
	b := &m.back
	defer b.wg.Done()
	t := time.NewTimer(pollConnected)
	defer t.Stop()
	for {
		select {
		case <-b.stop:
			return
		case <-t.C:
		}
		m.pollOnce()
		wait := pollScan
		b.mu.Lock()
		if len(b.pads) > 0 {
			wait = pollConnected
		}
		b.mu.Unlock()
		t.Reset(wait)
	}
}

// pollOnce connects, updates and disconnects pads. A controller without the
// extended profile (a remote) is not a gamepad.
func (m *Manager) pollOnce() {
	b := &m.back
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	ns.Pool(func() {
		there := b.list()
		for _, c := range there {
			r, ok := readController(c)
			if !ok {
				continue
			}
			id, known := b.pads[c]
			if !known {
				name, _ := ns.GoString(ns.Send(c, "vendorName"), 256)
				if name == "" {
					name = "Game Controller"
				}
				if id, ok = m.attach(&device{name: name}, true); !ok {
					continue
				}
				b.pads[ns.Retain(c)] = id
			}
			m.update(id, decodeGameController(r, m.cfg.dz))
		}
		var gone []ns.ID
		for c := range b.pads {
			if !slices.Contains(there, c) {
				gone = append(gone, c)
			}
		}
		slices.SortFunc(gone, func(x, y ns.ID) int { return int(b.pads[x] - b.pads[y]) })
		for _, c := range gone {
			m.detach(b.pads[c])
			delete(b.pads, c)
			ns.Release(c)
		}
	})
}

// The elements of GCExtendedGamepad and its subclasses that are buttons.
// Those a system or a pad lacks are left released.
var controllerButtons = [...]struct {
	name string
	b    Button
}{
	{"buttonA", South}, {"buttonB", East}, {"buttonX", West}, {"buttonY", North},
	{"leftShoulder", LeftShoulder}, {"rightShoulder", RightShoulder},
	{"buttonOptions", Back}, {"buttonMenu", Start}, {"buttonHome", Guide},
	{"leftThumbstickButton", LeftStick}, {"rightThumbstickButton", RightStick},
	{"buttonShare", Misc1}, {"touchpadButton", Touchpad},
	{"paddleButton1", Paddle1}, {"paddleButton2", Paddle2}, {"paddleButton3", Paddle3}, {"paddleButton4", Paddle4},
}

// element is a property of a profile, 0 when the object has none of that name:
// sending an unknown message would end the program.
func element(obj ns.ID, name string) ns.ID {
	if !ns.Bool(obj, "respondsToSelector:", ns.Sel(name)) {
		return 0
	}
	return ns.Send(obj, name)
}

// value is the float an input element holds, which comes back in the low half
// of the register.
func value(obj ns.ID) float32 {
	return math.Float32frombits(uint32(math.Float64bits(ns.Float(obj, "value"))))
}

func readController(c ns.ID) (r gameControllerReading, ok bool) {
	pad := element(c, "extendedGamepad")
	if pad == 0 {
		return r, false
	}
	for _, e := range controllerButtons {
		if ns.Bool(element(pad, e.name), "isPressed") {
			r.buttons |= 1 << e.b
		}
	}
	dpad := element(pad, "dpad")
	for _, e := range [...]struct {
		name string
		b    Button
	}{{"up", DPadUp}, {"down", DPadDown}, {"left", DPadLeft}, {"right", DPadRight}} {
		if ns.Bool(element(dpad, e.name), "isPressed") {
			r.buttons |= 1 << e.b
		}
	}
	left, right := element(pad, "leftThumbstick"), element(pad, "rightThumbstick")
	r.leftX, r.leftY = value(element(left, "xAxis")), value(element(left, "yAxis"))
	r.rightX, r.rightY = value(element(right, "xAxis")), value(element(right, "yAxis"))
	r.leftTrigger, r.rightTrigger = value(element(pad, "leftTrigger")), value(element(pad, "rightTrigger"))
	return r, true
}
