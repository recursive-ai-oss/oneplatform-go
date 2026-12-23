package gamepad

import (
	"errors"
	"slices"
)

// PadID identifies a pad in a Pads set. IDs are never reused within a set.
type PadID int

// ErrNoPad is returned for a PadID that is not connected.
var ErrNoPad = errors.New("gamepad: no such pad")

// MaxPads is the most pads one Pads set holds at once.
const MaxPads = 64

// ErrTooManyPads is returned by Connect when MaxPads are connected.
var ErrTooManyPads = errors.New("gamepad: too many pads")

// Pad is a connected pad: its name and its standard-layout state.
type Pad struct {
	// ID names the pad while it is connected; Name is what the device reports.
	ID   PadID
	Name string
	// Mapped says the pad was identified (a database mapping or the platform's
	// own standard layout); a pad that is not is read with the standard layout
	// assumed.
	Mapped bool
	// CanRumble says the pad has motors.
	CanRumble bool
	State     State
}

// Pads is the set of connected pads and the single place their changes
// become events. Backends and test injectors alike call Connect, SetButton,
// SetAxis and Update; each returns the events that resulted, in order, and
// changes that change nothing return none. Injected values are stored as
// given: dead zones belong to the decoders (DecodeXInput, NewEvdev) that
// read real hardware. Pads is not safe for concurrent use.
type Pads struct {
	next PadID
	pads []*Pad
}

// Connect adds a pad at rest and returns its ID and the Connected event.
func (p *Pads) Connect(name string, mapped, canRumble bool) (PadID, []Event, error) {
	if len(p.pads) >= MaxPads {
		return 0, nil, ErrTooManyPads
	}
	id := p.next
	p.next++
	p.pads = append(p.pads, &Pad{ID: id, Name: name, Mapped: mapped, CanRumble: canRumble})
	return id, []Event{{Kind: Connected, Pad: id}}, nil
}

func (p *Pads) find(id PadID) *Pad {
	for _, pad := range p.pads {
		if pad.ID == id {
			return pad
		}
	}
	return nil
}

// Disconnect removes a pad and returns the Disconnected event.
func (p *Pads) Disconnect(id PadID) ([]Event, error) {
	i := slices.IndexFunc(p.pads, func(pad *Pad) bool { return pad.ID == id })
	if i < 0 {
		return nil, ErrNoPad
	}
	p.pads = slices.Delete(p.pads, i, i+1)
	return []Event{{Kind: Disconnected, Pad: id}}, nil
}

// Pad returns a copy of a connected pad.
func (p *Pads) Pad(id PadID) (Pad, bool) {
	if pad := p.find(id); pad != nil {
		return *pad, true
	}
	return Pad{}, false
}

// Len returns the number of connected pads.
func (p *Pads) Len() int { return len(p.pads) }

// SetButton holds or releases one button.
func (p *Pads) SetButton(id PadID, b Button, down bool) ([]Event, error) {
	pad := p.find(id)
	if pad == nil {
		return nil, ErrNoPad
	}
	return p.Update(id, pad.State.SetButton(b, down))
}

// SetAxis moves one axis; the value is clamped to the axis's range.
func (p *Pads) SetAxis(id PadID, a Axis, v float64) ([]Event, error) {
	pad := p.find(id)
	if pad == nil {
		return nil, ErrNoPad
	}
	return p.Update(id, pad.State.SetAxis(a, v))
}

// Update replaces a pad's whole state, as a backend does after decoding one
// hardware report, and returns the changes.
func (p *Pads) Update(id PadID, next State) ([]Event, error) {
	pad := p.find(id)
	if pad == nil {
		return nil, ErrNoPad
	}
	ev := Diff(pad.State, next)
	pad.State = next
	for i := range ev {
		ev[i].Pad = id
	}
	return ev, nil
}
