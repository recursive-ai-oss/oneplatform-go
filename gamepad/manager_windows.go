//go:build windows

package gamepad

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// xinputSlots is the number of pads XInput addresses
// (https://learn.microsoft.com/windows/win32/xinput/getting-started-with-xinput,
// XUSER_MAX_COUNT).
const xinputSlots = 4

const (
	pollConnected = 8 * time.Millisecond // about 125 Hz while a pad is plugged in
	pollScan      = time.Second          // looking for new pads costs a call per empty slot
)

// backend polls the four XInput slots. XInput has no change notification:
// a state read returns a packet number that moves when the pad does, so only
// changed packets are decoded.
type backend struct {
	stop   chan struct{}
	wg     sync.WaitGroup
	mu     sync.Mutex
	slots  [xinputSlots]xslot
	closed bool
}

type xslot struct {
	id     PadID
	up     bool
	packet uint32
	rum    *xrumbler
}

func (m *Manager) startBackend() error {
	b := &m.back
	b.stop = make(chan struct{})
	if !w32.XInputAvailable() {
		return nil // no xinput1_4.dll: no gamepads, as a machine with none
	}
	m.pollOnce()
	b.wg.Add(1)
	go m.pollLoop()
	return nil
}

func (m *Manager) stopBackend() error {
	b := &m.back
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	close(b.stop)
	b.wg.Wait()
	for i := range b.slots {
		if r := b.slots[i].rum; r != nil {
			r.off()
		}
	}
	return nil
}

// rescan looks at every slot now, without waiting for the next poll.
func (m *Manager) rescan() { m.pollOnce() }

func (m *Manager) pollLoop() {
	defer m.back.wg.Done()
	t := time.NewTimer(pollScan)
	defer t.Stop()
	for {
		select {
		case <-m.back.stop:
			return
		case <-t.C:
		}
		m.pollOnce()
		wait := pollScan
		m.back.mu.Lock()
		for i := range m.back.slots {
			if m.back.slots[i].up {
				wait = pollConnected
			}
		}
		m.back.mu.Unlock()
		t.Reset(wait)
	}
}

// pollOnce reads every slot, connecting, updating and disconnecting pads.
func (m *Manager) pollOnce() {
	b := &m.back
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for i := range b.slots {
		s := &b.slots[i]
		st, ok := w32.XInputGetState(i)
		switch {
		case ok && !s.up:
			r := &xrumbler{slot: i}
			dev := &device{name: fmt.Sprintf("Xbox Controller (XInput %d)", i), rum: r}
			id, attached := m.attach(dev, true)
			if !attached {
				continue
			}
			s.id, s.up, s.rum, s.packet = id, true, r, st.Packet
			m.update(id, DecodeXInput(report(st), m.cfg.dz))
		case ok && s.up:
			if st.Packet != s.packet {
				s.packet = st.Packet
				m.update(s.id, DecodeXInput(report(st), m.cfg.dz))
			}
		case !ok && s.up:
			s.up = false
			if s.rum != nil {
				s.rum.off()
				s.rum = nil
			}
			m.detach(s.id)
		}
	}
}

func report(s w32.XInputState) XInputReport {
	return XInputReport{Buttons: s.Buttons, LeftTrigger: s.LT, RightTrigger: s.RT,
		ThumbLX: s.LX, ThumbLY: s.LY, ThumbRX: s.RX, ThumbRY: s.RY}
}

// xrumbler drives a pad's two motors with XInputSetState and stops them
// after the requested time; a newer request cancels the older stop.
type xrumbler struct {
	slot int
	gen  atomic.Uint64
}

// rumble sets the strong (low-frequency) and weak (high-frequency) motors
// (https://learn.microsoft.com/windows/win32/api/xinput/ns-xinput-xinput_vibration).
func (r *xrumbler) rumble(strong, weak, lengthMS uint16) error {
	if !w32.XInputSetState(r.slot, strong, weak) {
		return fmt.Errorf("gamepad: XInputSetState failed for pad %d", r.slot)
	}
	g := r.gen.Add(1)
	time.AfterFunc(time.Duration(lengthMS)*time.Millisecond, func() {
		if r.gen.Load() == g {
			w32.XInputSetState(r.slot, 0, 0)
		}
	})
	return nil
}

func (r *xrumbler) off() {
	r.gen.Add(1)
	w32.XInputSetState(r.slot, 0, 0)
}
