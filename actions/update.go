package actions

import (
	"fmt"
	"math"

	"recursiveai.org/go/oneplatform/gamepad"
)

// Driver is another producer of action values next to the devices: a device
// poll, a test, a replay. Values stay until changed, and the strongest of all
// sources wins. Make one with [Map.NewDriver]; [Map.Injected] is the one every
// map has.
type Driver struct {
	m      *Map
	name   string
	values map[*Action][2]float64
	pulses map[*Action]bool
}

// NewDriver makes an extra source other code can drive: a replay, an
// on-screen stick. name is a label for reports.
func (m *Map) NewDriver(name string) *Driver {
	d := &Driver{m: m, name: name, values: map[*Action][2]float64{}, pulses: map[*Action]bool{}}
	m.drivers = append(m.drivers, d)
	return d
}

// Injected returns the driver for actions injected from outside the devices:
// scenarios, tests and live control set values here as if a player held the
// input.
func (m *Map) Injected() *Driver { return m.injected }

// Name returns the driver's label.
func (d *Driver) Name() string { return d.name }

func (d *Driver) action(name string) (*Action, error) { return d.m.Action(name) }

// Set holds a button down, or an analog action at full, until released. For a
// vector it holds x at full.
func (d *Driver) Set(action string, down bool) error {
	a, err := d.action(action)
	if err != nil {
		return err
	}
	v := 0.0
	if down {
		v = 1
	}
	d.values[a] = [2]float64{v, 0}
	return nil
}

// SetValue holds an axis or vector at (x, y) until changed; y matters only for
// vectors, where down is positive. For a button, x is its strength. Injected
// values bypass the dead zone.
func (d *Driver) SetValue(action string, x, y float64) error {
	a, err := d.action(action)
	if err != nil {
		return err
	}
	d.values[a] = [2]float64{finite(x), finite(y)}
	return nil
}

// Pulse presses a button for exactly one frame: it reads held and pressed at
// the next [Map.Update], then released.
func (d *Driver) Pulse(action string) error {
	a, err := d.action(action)
	if err != nil {
		return err
	}
	d.pulses[a] = true
	return nil
}

// Release lets go of one action.
func (d *Driver) Release(action string) error {
	a, err := d.action(action)
	if err != nil {
		return err
	}
	delete(d.values, a)
	delete(d.pulses, a)
	return nil
}

// Clear lets go of everything this driver holds.
func (d *Driver) Clear() {
	clear(d.values)
	clear(d.pulses)
}

// Update computes every action's state for this frame from the devices (as
// [Map.Observe] saw them) and the drivers. Call it once per frame, after the
// frame's events were observed. width and height are the window size in
// pixels, which touch regions divide.
func (m *Map) Update(width, height int) {
	if m.OnUpdating != nil {
		m.OnUpdating()
	}
	d := &m.dev
	d.wheel = d.wheelPending
	d.wheelPending = [2]float64{}
	w, h := float64(width), float64(height)

	for _, a := range m.actions {
		if !a.ctx.active {
			// One release edge for an action held when its context went off.
			a.held, a.pressed, a.released = false, false, a.prevHeld
			a.prevHeld = false
			a.x, a.y = 0, 0
			continue
		}
		x, y, latched := m.compute(a, w, h)
		var held bool
		switch a.kind {
		case Button:
			held = x >= a.threshold
		case Axis:
			held = math.Abs(x) >= a.threshold
		default:
			held = math.Hypot(x, y) >= a.threshold
		}
		a.x, a.y = x, y
		a.held = held
		a.pressed = held && !a.prevHeld
		a.released = !held && a.prevHeld
		if latched && !a.prevHeld {
			a.pressed = true
			a.released = !held
		}
		a.prevHeld = held
	}

	for _, dr := range m.drivers {
		clear(dr.pulses)
	}
	d.keyLatch = [256]bool{}
	d.mouseLatch = [numMouseButtons]bool{}
	for _, p := range d.pads {
		p.latch = 0
	}
}

// compute returns an action's value from every binding and driver: the
// strongest wins. latched reports a digital source that was pressed and
// released within the frame.
func (m *Map) compute(a *Action, w, h float64) (x, y float64, latched bool) {
	dz := 0.0
	if a.kind != Button {
		dz = a.deadZone
	}
	best := -1.0
	consider := func(cx, cy float64) {
		mag := math.Abs(cx)
		if a.kind == Vector {
			mag = math.Hypot(cx, cy)
		}
		if mag > best {
			best, x, y = mag, cx, cy
		}
	}
	for _, b := range a.bindings {
		switch a.kind {
		case Button:
			if b.shape != ShapeOne {
				continue
			}
			s := b.parts[0]
			consider(math.Min(1, math.Max(0, m.sourceValue(s, 0, w, h))), 0)
			if m.sourceLatched(s) {
				latched = true
			}
		case Axis:
			switch b.shape {
			case ShapeOne:
				consider(m.sourceValue(b.parts[0], dz, w, h), 0)
			case ShapePair:
				neg := math.Max(0, m.sourceValue(b.parts[0], dz, w, h))
				pos := math.Max(0, m.sourceValue(b.parts[1], dz, w, h))
				consider(math.Max(-1, math.Min(1, pos-neg)), 0)
			}
		default:
			switch b.shape {
			case ShapeQuad:
				p := func(i int) float64 { return math.Max(0, m.sourceValue(b.parts[i], dz, w, h)) }
				qx, qy := p(1)-p(0), p(3)-p(2)
				if l := math.Hypot(qx, qy); l > 1 {
					qx, qy = qx/l, qy/l
				}
				consider(qx, qy)
			case ShapeStick:
				consider(m.stick(gamepad.Axis(b.parts[0].code), dz))
			}
		}
	}
	for _, dr := range m.drivers {
		if v, ok := dr.values[a]; ok {
			consider(v[0], v[1])
		}
		if dr.pulses[a] {
			consider(1, 0)
		}
	}
	if best < 0 {
		return 0, 0, latched
	}
	return x, y, latched
}

// sourceValue is a source's signed value this frame: 0 or 1 for digital
// sources, the axis position times its sign (with the dead zone applied) for
// pad axes, signed notches for the wheel.
func (m *Map) sourceValue(s Source, dz, w, h float64) float64 {
	d := &m.dev
	switch s.kind {
	case KindKey:
		if !d.captured && d.keyDown[s.code] {
			return 1
		}
	case KindMouse:
		if d.mouseDown[s.code] {
			return 1
		}
	case KindPadButton:
		for _, p := range d.pads {
			if p.state.Down(gamepad.Button(s.code)) {
				return 1
			}
		}
	case KindPadAxis:
		best := 0.0
		for _, p := range d.pads {
			v := p.state.Axis(gamepad.Axis(s.code)) * float64(s.sign)
			if math.Abs(v) > math.Abs(best) {
				best = v
			}
		}
		return rescale(best, dz)
	case KindWheel:
		return d.wheel[s.code] * float64(s.sign)
	case KindTouch:
		for _, t := range d.touches {
			if Region(s.code).contains(t.x, t.y, w, h) {
				return 1
			}
		}
	}
	return 0
}

// sourceLatched reports whether a digital source was pressed since the last
// frame, even if it is up again now.
func (m *Map) sourceLatched(s Source) bool {
	d := &m.dev
	switch s.kind {
	case KindKey:
		return d.keyLatch[s.code]
	case KindMouse:
		return d.mouseLatch[s.code]
	case KindPadButton:
		for _, p := range d.pads {
			if p.latch&(1<<s.code) != 0 {
				return true
			}
		}
	}
	return false
}

// rescale applies a dead zone to one axis value: values closer to the centre
// than dz read zero and the rest is rescaled to start from zero.
func rescale(v, dz float64) float64 {
	a := math.Abs(v)
	if a <= dz {
		return 0
	}
	if dz <= 0 {
		return v
	}
	return math.Copysign((a-dz)/(1-dz), v)
}

// stick reads the strongest pad's stick whose X axis is xAxis (Y follows) with
// a circular dead zone: the magnitude is clipped at 1 and rescaled from the
// dead zone, along the stick's direction.
func (m *Map) stick(xAxis gamepad.Axis, dz float64) (float64, float64) {
	bx, by, bm := 0.0, 0.0, 0.0
	for _, p := range m.dev.pads {
		sx, sy := p.state.Axis(xAxis), p.state.Axis(xAxis+1)
		if mag := math.Hypot(sx, sy); mag > bm {
			bx, by, bm = sx, sy, mag
		}
	}
	if bm <= dz || bm == 0 {
		return 0, 0
	}
	scaled := (math.Min(bm, 1) - dz) / (1 - dz)
	return bx / bm * scaled, by / bm * scaled
}

// String describes the event for logs.
func (e Event) String() string {
	switch e.Kind {
	case EventKey:
		return fmt.Sprintf("key %s down=%v", e.Key, e.Down)
	case EventMouseButton:
		return fmt.Sprintf("mouse %s down=%v", e.Mouse, e.Down)
	case EventWheel:
		return fmt.Sprintf("wheel %g,%g", e.DX, e.DY)
	case EventTouch:
		return fmt.Sprintf("touch %d %g,%g down=%v", e.Touch, e.X, e.Y, e.Down)
	case EventPadConnected:
		return fmt.Sprintf("pad %d connected", e.Pad)
	case EventPadDisconnected:
		return fmt.Sprintf("pad %d disconnected", e.Pad)
	case EventPadButton:
		return fmt.Sprintf("pad %d %s down=%v", e.Pad, e.Button, e.Down)
	case EventPadAxis:
		return fmt.Sprintf("pad %d %s=%g", e.Pad, e.Axis, e.Value)
	}
	return "event"
}
