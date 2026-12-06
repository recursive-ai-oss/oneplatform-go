package gamepad

import "recursiveai.org/go/oneplatform/event"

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
