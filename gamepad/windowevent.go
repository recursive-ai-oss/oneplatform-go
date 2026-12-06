package gamepad

import (
	"sync"

	"recursiveai.org/go/oneplatform/event"
)

// WindowEvent converts one Manager event into the event the window API
// delivers, so an application loop can treat pads like any other input. The
// pad's name for a Connected event is read from the manager; it is empty if
// the pad has already gone. A Disconnected event keeps the pad's ID.
func (m *Manager) WindowEvent(ev Event) event.Event {
	pad := int(ev.Pad)
	switch ev.Kind {
	case Connected:
		name := ""
		if p, ok := m.Pad(ev.Pad); ok {
			name = p.Name
		}
		return event.GamepadConnected{Pad: pad, Name: name}
	case Disconnected:
		return event.GamepadDisconnected{Pad: pad}
	case ButtonDown, ButtonUp:
		return event.GamepadButton{Pad: pad, Button: int(ev.Button), Down: ev.Kind == ButtonDown}
	case AxisMoved:
		return event.GamepadAxis{Pad: pad, Axis: int(ev.Axis), Value: float32(ev.Value)}
	}
	return nil
}

// Source is a [Manager] presented as a source of window events: pass it to
// the window API's device-source option so pad changes arrive in the same loop
// as keys and pointers. Build one with [NewSource].
type Source struct {
	m    *Manager
	out  chan event.Event
	done chan struct{}
	stop chan struct{}
	once sync.Once
}

// NewSource starts a Manager with the options and converts its events with
// [Manager.WindowEvent]. wake, if not nil, is called after each queued event
// from the source's own goroutine, so a loop blocked in the window system can
// drain [Source.Events]. Events are queued without loss while the source is
// open; a reader that stops reading holds back only this source's goroutine.
func NewSource(wake func(), opts ...ManagerOption) (*Source, error) {
	m, err := NewManager(opts...)
	if err != nil {
		return nil, err
	}
	s := &Source{m: m, out: make(chan event.Event, 1024), done: make(chan struct{}), stop: make(chan struct{})}
	go func() {
		defer close(s.done)
		for ev := range m.Events() {
			we := m.WindowEvent(ev)
			if we == nil {
				continue
			}
			select {
			case s.out <- we:
				if wake != nil {
					wake()
				}
			case <-s.stop:
				return
			}
		}
	}()
	return s, nil
}

// Manager returns the underlying manager, for mappings, state and rumble.
func (s *Source) Manager() *Manager { return s.m }

// Events returns the converted events. The channel is never closed; stop
// reading when the source is closed.
func (s *Source) Events() <-chan event.Event { return s.out }

// Close stops the manager and its goroutine and releases every device file.
// It is safe to call more than once.
func (s *Source) Close() error {
	var err error
	s.once.Do(func() {
		err = s.m.Close()
		close(s.stop)
		<-s.done
	})
	return err
}
