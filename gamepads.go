package oneplatform

import (
	"errors"
	"sync"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
)

// padSource turns the changes a gamepad manager reports into window events and
// wakes the app for each.
type padSource struct {
	m    *gamepad.Manager
	out  chan event.Event
	done chan struct{}
	stop chan struct{}
	once sync.Once
}

// openPads starts reading the system's pads. A system without a reader is not
// an error: it has no pads, and the source is nil.
func openPads(wake func(), opts ...gamepad.ManagerOption) (*padSource, error) {
	m, err := gamepad.NewManager(opts...)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := &padSource{m: m, out: make(chan event.Event, 1024), done: make(chan struct{}), stop: make(chan struct{})}
	go func() {
		defer close(s.done)
		for ev := range m.Events() {
			we := padEvent(m, ev)
			if we == nil {
				continue
			}
			select {
			case s.out <- we:
				wake()
			case <-s.stop:
				return
			}
		}
	}()
	return s, nil
}

// padEvent is the window event for a manager's event, or nil. The name of a
// pad that has already gone again is empty.
func padEvent(m *gamepad.Manager, ev gamepad.Event) event.Event {
	pad := ev.Pad
	switch ev.Kind {
	case gamepad.Connected:
		name := ""
		if p, ok := m.Pad(ev.Pad); ok {
			name = p.Name
		}
		return event.GamepadConnected{Pad: pad, Name: name}
	case gamepad.Disconnected:
		return event.GamepadDisconnected{Pad: pad}
	case gamepad.ButtonDown, gamepad.ButtonUp:
		return event.GamepadButton{Pad: pad, Button: ev.Button, Down: ev.Kind == gamepad.ButtonDown}
	case gamepad.AxisMoved:
		return event.GamepadAxis{Pad: pad, Axis: ev.Axis, Value: float32(ev.Value)}
	}
	return nil
}

func (s *padSource) close() error {
	var err error
	s.once.Do(func() {
		err = s.m.Close()
		close(s.stop)
		<-s.done
	})
	return err
}
