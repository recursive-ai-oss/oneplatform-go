package gamepad

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Event types and codes from linux/input-event-codes.h.
const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	synReport  = 0
	synDropped = 3

	keyMax      = 0x2ff
	btnJoystick = 0x120 // first code of the gamepad and joystick button range

	absX, absY, absZ    = 0x00, 0x01, 0x02
	absRX, absRY, absRZ = 0x03, 0x04, 0x05
	absHat0X            = 0x10
	absHat3Y            = 0x17
	absMax              = 0x3f

	btnSouth, btnEast, btnNorth, btnWest = 0x130, 0x131, 0x133, 0x134
	btnTL, btnTR, btnTL2, btnTR2         = 0x136, 0x137, 0x138, 0x139
	btnSelect, btnStart, btnMode         = 0x13a, 0x13b, 0x13c
	btnThumbL, btnThumbR                 = 0x13d, 0x13e
	btnDPadUp, btnDPadDown               = 0x220, 0x221
	btnDPadLeft, btnDPadRight            = 0x222, 0x223
)

// EvdevRecordSize is the size of one input_event record as ParseEvdevEvents
// reads it: the 64-bit Linux layout, a 16-byte timestamp, then type (u16),
// code (u16) and value (s32), little-endian.
const EvdevRecordSize = 24

// EvdevEvent is one input_event: a type (EV_KEY 1, EV_ABS 3, EV_SYN 0), a code
// and a value. The timestamp is not needed to decode a gamepad.
type EvdevEvent struct {
	// Type, Code and Value are those of the kernel's input_event.
	Type, Code uint16
	Value      int32
}

// ErrTruncatedEvents is returned by ParseEvdevEvents for a stream that ends
// inside a record.
var ErrTruncatedEvents = errors.New("gamepad: truncated evdev event stream")

// ParseEvdevEvents decodes a byte stream of 64-bit little-endian input_event
// records, as read from /dev/input/event*. A trailing partial record is
// returned as ErrTruncatedEvents together with the records before it.
func ParseEvdevEvents(b []byte) ([]EvdevEvent, error) {
	n := len(b) / EvdevRecordSize
	ev := make([]EvdevEvent, n)
	for i := range ev {
		r := b[i*EvdevRecordSize:]
		ev[i] = EvdevEvent{
			Type:  binary.LittleEndian.Uint16(r[16:]),
			Code:  binary.LittleEndian.Uint16(r[18:]),
			Value: int32(binary.LittleEndian.Uint32(r[20:])),
		}
	}
	if len(b)%EvdevRecordSize != 0 {
		return ev, ErrTruncatedEvents
	}
	return ev, nil
}

// EvdevAxis describes one absolute axis of a device: its code (ABS_*), the
// range the kernel reports for it and its value when the device was opened.
type EvdevAxis struct {
	// Code is the ABS_* code; Min and Max are the range the kernel reports.
	Code     uint16
	Min, Max int32
	// Value is the axis's current value at open time; it is clamped into
	// Min..Max. Leave it zero when unknown.
	Value int32
}

// EvdevInfo is what a platform backend reads about a device: its identity,
// the key codes and absolute axes it has, and whether it can rumble.
type EvdevInfo struct {
	// Name is the device's name; Bus, Vendor, Product and Version identify it.
	Name                          string
	Bus, Vendor, Product, Version uint16
	// Keys lists the EV_KEY codes the device has, in any order.
	Keys []uint16
	// Abs lists the EV_ABS axes the device has, in any order.
	Abs       []EvdevAxis
	CanRumble bool
}

// GUID returns the device's identifier in the 32-digit form mapping strings
// use: bus, vendor, product and version as little-endian 16-bit fields, each
// followed by two zero bytes (the name checksum slot is left zero; Database.Find
// ignores it).
func (i EvdevInfo) GUID() string {
	return fmt.Sprintf("%02x%02x0000%02x%02x0000%02x%02x0000%02x%02x0000",
		byte(i.Bus), byte(i.Bus>>8), byte(i.Vendor), byte(i.Vendor>>8),
		byte(i.Product), byte(i.Product>>8), byte(i.Version), byte(i.Version>>8))
}

type absState struct {
	present  bool
	min, max int32
	value    int32
}

// Evdev turns a device's event stream into standard-layout states and
// events. Changes are applied when the kernel ends a packet with SYN_REPORT,
// as input.h specifies. An Evdev is not safe for concurrent use.
type Evdev struct {
	mapping *Mapping
	dz      DeadZones
	keyDown [keyMax + 1]bool
	abs     [absMax + 1]absState
	rawKeys []uint16 // mapped: key codes from BTN_JOYSTICK up, ascending
	rawAbs  []uint16 // mapped: non-hat axis codes, ascending
	dropped bool     // between SYN_DROPPED and the next SYN_REPORT
	state   State
	buttons []bool // scratch for the report
	axes    []float64
}

// NewEvdev prepares to decode a device. With a nil mapping the Linux Gamepad
// Specification's standard layout applies (the kernel's own button and axis
// codes). With a mapping, raw button n is the n-th key code the device has at
// or above BTN_JOYSTICK in ascending order, raw axis n the n-th ABS code in
// ascending order with the hats left out, and hat n is ABS_HAT<n>X and Y.
// Dead zones are applied to the result; the zero value filters nothing.
func NewEvdev(info EvdevInfo, m *Mapping, dz DeadZones) *Evdev {
	e := &Evdev{mapping: m, dz: dz}
	for _, a := range info.Abs {
		if a.Code > absMax {
			continue
		}
		e.abs[a.Code] = absState{present: true, min: a.Min, max: a.Max, value: max(a.Min, min(a.Max, a.Value))}
		if a.Code < absHat0X || a.Code > absHat3Y {
			e.rawAbs = append(e.rawAbs, a.Code)
		}
	}
	for _, k := range info.Keys {
		if k >= btnJoystick && k <= keyMax {
			e.rawKeys = append(e.rawKeys, k)
		}
	}
	slices.Sort(e.rawKeys)
	e.rawKeys = slices.Compact(e.rawKeys)
	slices.Sort(e.rawAbs)
	e.rawAbs = slices.Compact(e.rawAbs)
	e.buttons = make([]bool, len(e.rawKeys))
	e.axes = make([]float64, len(e.rawAbs))
	return e
}

// Mapped reports whether a database mapping drives this device.
func (e *Evdev) Mapped() bool { return e.mapping != nil }

// State returns the state as of the last SYN_REPORT.
func (e *Evdev) State() State { return e.state }

// Feed takes one event. At a SYN_REPORT it applies the packet and returns what
// changed; every other event returns nil. After SYN_DROPPED the kernel has
// lost events: the rest of that packet is discarded.
func (e *Evdev) Feed(ev EvdevEvent) []Event {
	switch ev.Type {
	case evKey:
		if ev.Code <= keyMax && !e.dropped {
			e.keyDown[ev.Code] = ev.Value != 0 // 2 is auto-repeat: still held
		}
	case evAbs:
		if ev.Code <= absMax && e.abs[ev.Code].present && !e.dropped {
			e.abs[ev.Code].value = ev.Value
		}
	case evSyn:
		switch ev.Code {
		case synDropped:
			e.dropped = true
		case synReport:
			if e.dropped {
				e.dropped = false
				return nil
			}
			next := e.dz.Filter(e.compute())
			d := Diff(e.state, next)
			e.state = next
			return d
		}
	}
	return nil
}

// FeedAll feeds every event in order and returns all the changes.
func (e *Evdev) FeedAll(events []EvdevEvent) []Event {
	var out []Event
	for _, ev := range events {
		out = append(out, e.Feed(ev)...)
	}
	return out
}

func (e *Evdev) compute() State {
	if e.mapping != nil {
		return e.mapping.Apply(e.report())
	}
	return e.standard()
}

// norm scales an axis to -1..1 across its range; a degenerate range reads 0.
func (a *absState) norm() float64 {
	if a.max <= a.min {
		return 0
	}
	return (float64(a.value)-float64(a.min))/(float64(a.max)-float64(a.min))*2 - 1
}

func (e *Evdev) report() Report {
	for i, c := range e.rawKeys {
		e.buttons[i] = e.keyDown[c]
	}
	for i, c := range e.rawAbs {
		e.axes[i] = e.abs[c].norm()
	}
	var hats [4]uint8
	for n := range hats {
		hats[n] = e.hatMask(absHat0X + 2*n)
	}
	return Report{Buttons: e.buttons, Axes: e.axes, Hats: hats[:]}
}

// hatMask reads the hat on axes code (X) and code+1 (Y): up 1, right 2, down 4, left 8.
func (e *Evdev) hatMask(code int) uint8 {
	var m uint8
	if y := e.abs[code+1]; y.present {
		if y.value < 0 {
			m |= 1
		} else if y.value > 0 {
			m |= 4
		}
	}
	if x := e.abs[code]; x.present {
		if x.value > 0 {
			m |= 2
		} else if x.value < 0 {
			m |= 8
		}
	}
	return m
}

var standardKeys = [...]struct {
	code int
	b    Button
}{
	{btnSouth, South}, {btnEast, East}, {btnNorth, North}, {btnWest, West},
	{btnTL, LeftShoulder}, {btnTR, RightShoulder}, {btnSelect, Back}, {btnStart, Start},
	{btnMode, Guide}, {btnThumbL, LeftStick}, {btnThumbR, RightStick},
	{btnDPadUp, DPadUp}, {btnDPadDown, DPadDown}, {btnDPadLeft, DPadLeft}, {btnDPadRight, DPadRight},
}

// standard applies the Linux Gamepad Specification: the kernel's codes for
// face, shoulder, menu and stick buttons, ABS_X/Y and ABS_RX/RY for the
// sticks, ABS_Z and ABS_RZ (or BTN_TL2 and BTN_TR2 when the pad has no
// analog trigger) for the triggers, and the first hat for the D-pad.
func (e *Evdev) standard() State {
	var s State
	for _, k := range standardKeys {
		if e.keyDown[k.code] {
			s = s.SetButton(k.b, true)
		}
	}
	if h := e.hatMask(absHat0X); h != 0 {
		for _, d := range [...]struct {
			bit uint8
			b   Button
		}{{1, DPadUp}, {2, DPadRight}, {4, DPadDown}, {8, DPadLeft}} {
			if h&d.bit != 0 {
				s = s.SetButton(d.b, true)
			}
		}
	}
	for _, st := range [...]struct {
		code uint16
		a    Axis
	}{{absX, LeftX}, {absY, LeftY}, {absRX, RightX}, {absRY, RightY}} {
		if a := &e.abs[st.code]; a.present {
			s = s.SetAxis(st.a, a.norm())
		}
	}
	for _, t := range [...]struct {
		code uint16
		key  int
		a    Axis
	}{{absZ, btnTL2, LeftTrigger}, {absRZ, btnTR2, RightTrigger}} {
		if a := &e.abs[t.code]; a.present {
			s = s.SetAxis(t.a, (a.norm()+1)/2)
		} else if e.keyDown[t.key] {
			s = s.SetAxis(t.a, 1)
		}
	}
	return s
}

// keyCodes lists the key codes the device was described with, ascending, for
// a resynchronisation after the kernel dropped events.
func (e *Evdev) keyCodes() []uint16 { return slices.Clone(e.rawKeys) }

// absCodes lists the absolute axes the device has, ascending.
func (e *Evdev) absCodes() []uint16 {
	var out []uint16
	for c := range e.abs {
		if e.abs[c].present {
			out = append(out, uint16(c))
		}
	}
	return out
}
