package gamepad

import (
	"errors"
	"fmt"
	"iter"
	"strconv"
	"strings"
)

// ErrInvalidMapping is wrapped by every error ParseMapping returns.
var ErrInvalidMapping = errors.New("gamepad: invalid mapping string")

// Limits on mapping text. A mapping string comes from files and the network,
// so its size and fields are bounded before use.
const (
	// MaxMappingLine is the longest mapping string ParseMapping accepts, in bytes.
	MaxMappingLine = 4096
	// MaxMappingFields is the most comma-separated fields a mapping string may hold.
	MaxMappingFields = 256
	// MaxSourceIndex is the highest button, axis or hat number a mapping may name.
	MaxSourceIndex = 1023
)

type sourceKind uint8

const (
	srcButton sourceKind = iota + 1
	srcAxis
	srcHat
)

// source is the raw input a binding reads: bN, aN or hN.MASK, optionally a
// half axis (+aN, -aN) and optionally inverted (aN~).
type source struct {
	kind   sourceKind
	index  int
	mask   uint8 // hats: up 1, right 2, down 4, left 8
	half   int8  // +1 or -1 for a half axis, 0 for the whole axis
	invert bool
}

// binding feeds one target of the standard layout from one source.
type binding struct {
	src      source
	isAxis   bool
	button   Button
	axis     Axis
	halfSign int8 // +1 or -1 when the target is half of an axis ("+leftx"), else 0
}

// Mapping says how a controller's raw buttons, axes and hats become the
// standard layout. It is the parsed form of one SDL_GameControllerDB line,
// is immutable, and is safe for concurrent use.
type Mapping struct {
	guid, name, platform string
	bindings             []binding
}

// GUID returns the device identifier, 32 lower-case hexadecimal digits.
func (m *Mapping) GUID() string { return m.guid }

// Name returns the device name.
func (m *Mapping) Name() string { return m.name }

// Platform returns the platform field ("Linux", "Windows", "Mac OS X",
// "Android", "iOS"), or "" when the line has none.
func (m *Mapping) Platform() string { return m.platform }

// Buttons yields the standard buttons the mapping drives, in ascending order.
func (m *Mapping) Buttons() iter.Seq[Button] {
	return func(yield func(Button) bool) {
		var seen [NumButtons]bool
		for _, b := range m.bindings {
			if !b.isAxis {
				seen[b.button] = true
			}
		}
		for i, ok := range seen {
			if ok && !yield(Button(i)) {
				return
			}
		}
	}
}

// Axes yields the standard axes the mapping drives, in ascending order.
func (m *Mapping) Axes() iter.Seq[Axis] {
	return func(yield func(Axis) bool) {
		var seen [NumAxes]bool
		for _, b := range m.bindings {
			if b.isAxis {
				seen[b.axis] = true
			}
		}
		for i, ok := range seen {
			if ok && !yield(Axis(i)) {
				return
			}
		}
	}
}

var targetButtons = map[string]Button{
	"a": South, "b": East, "x": West, "y": North,
	"leftshoulder": LeftShoulder, "rightshoulder": RightShoulder,
	"back": Back, "start": Start, "guide": Guide,
	"leftstick": LeftStick, "rightstick": RightStick,
	"dpup": DPadUp, "dpdown": DPadDown, "dpleft": DPadLeft, "dpright": DPadRight,
	"misc1": Misc1, "touchpad": Touchpad,
	"paddle1": Paddle1, "paddle2": Paddle2, "paddle3": Paddle3, "paddle4": Paddle4,
}

var targetAxes = map[string]Axis{
	"leftx": LeftX, "lefty": LeftY, "rightx": RightX, "righty": RightY,
	"lefttrigger": LeftTrigger, "righttrigger": RightTrigger,
}

// ParseMapping reads one mapping string: "GUID,name,target:source,...", with
// an optional "platform:P" field. The GUID is 32 hexadecimal digits, in either
// case. A source is "bN" (button), "aN" (axis) or "hN.M" (hat N, direction
// mask M: up 1, right 2, down 4, left 8); axis sources take a "+" or "-"
// prefix for a half axis and a "~" suffix to invert. Buttons and axes are
// interchangeable: a button may drive a trigger, an axis a button. Fields
// the library does not use ("crc", "hint", targets it does not know) are
// skipped. A comment, a blank line or any malformed text is an error wrapping
// ErrInvalidMapping.
func ParseMapping(line string) (*Mapping, error) {
	bad := func(why string) (*Mapping, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidMapping, why)
	}
	if len(line) > MaxMappingLine {
		return bad("line too long")
	}
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return bad("empty or comment")
	}
	fields := strings.Split(line, ",")
	if len(fields) > MaxMappingFields {
		return bad("too many fields")
	}
	if len(fields) < 3 {
		return bad("need a GUID, a name and at least one field")
	}
	guid := strings.ToLower(strings.TrimSpace(fields[0]))
	if !validGUID(guid) {
		return bad("GUID must be 32 hexadecimal digits")
	}
	m := &Mapping{guid: guid, name: strings.TrimSpace(fields[1])}
	for _, f := range fields[2:] {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		key, val, ok := strings.Cut(f, ":")
		if !ok {
			return bad("field without ':': " + clip(f))
		}
		key = strings.TrimSpace(key)
		if key == "platform" {
			m.platform = strings.TrimSpace(val)
			continue
		}
		if val == "" {
			continue
		}
		var half int8
		switch {
		case strings.HasPrefix(key, "+"):
			half, key = 1, key[1:]
		case strings.HasPrefix(key, "-"):
			half, key = -1, key[1:]
		}
		btn, isBtn := targetButtons[key]
		ax, isAx := targetAxes[key]
		if !isBtn && !isAx {
			continue // crc, hint, and targets of newer database versions
		}
		src, err := parseSource(val)
		if err != nil {
			return bad(clip(f) + ": " + err.Error())
		}
		m.bindings = append(m.bindings, binding{src: src, isAxis: isAx, button: btn, axis: ax, halfSign: half})
	}
	return m, nil
}

func clip(s string) string {
	if len(s) > 48 {
		return s[:48] + "..."
	}
	return s
}

func validGUID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < 32; i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func parseSource(v string) (source, error) {
	var s source
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, "~") {
		s.invert, v = true, v[:len(v)-1]
	}
	switch {
	case strings.HasPrefix(v, "+"):
		s.half, v = 1, v[1:]
	case strings.HasPrefix(v, "-"):
		s.half, v = -1, v[1:]
	}
	if v == "" {
		return s, errors.New("empty source")
	}
	num := func(t string, limit int) (int, bool) {
		if t == "" || t[0] == '+' || t[0] == '-' {
			return 0, false
		}
		n, err := strconv.Atoi(t)
		return n, err == nil && n >= 0 && n <= limit
	}
	switch v[0] {
	case 'b', 'a':
		n, ok := num(v[1:], MaxSourceIndex)
		if !ok {
			return s, errors.New("bad source number")
		}
		s.index = n
		s.kind = srcButton
		if v[0] == 'a' {
			s.kind = srcAxis
		}
	case 'h':
		hat, dir, ok := strings.Cut(v[1:], ".")
		if !ok {
			return s, errors.New("hat source is hN.M")
		}
		n, ok1 := num(hat, MaxSourceIndex)
		m, ok2 := num(dir, 15)
		if !ok1 || !ok2 || m == 0 {
			return s, errors.New("bad hat source")
		}
		s.kind, s.index, s.mask = srcHat, n, uint8(m)
	default:
		return s, errors.New("source starts with b, a or h")
	}
	if s.kind != srcAxis {
		// A prefix or suffix on a button or hat means nothing; read the rest.
		s.half, s.invert = 0, false
	}
	return s, nil
}

// Report is one raw reading of a controller: its buttons, axes and hats in
// the order the mapping numbers them. Axis values run from -1 to 1. A hat is
// a bit mask: up 1, right 2, down 4, left 8. A mapping that names an input
// the report lacks reads it as released, zero, or centred.
type Report struct {
	// Buttons, Axes and Hats are indexed as the mapping numbers them.
	Buttons []bool
	Axes    []float64
	Hats    []uint8
}

func (r *Report) button(i int) bool { return i < len(r.Buttons) && r.Buttons[i] }

func (r *Report) axis(i int) float64 {
	if i >= len(r.Axes) {
		return 0
	}
	v := r.Axes[i]
	if v != v {
		return 0
	}
	return max(-1, min(1, v))
}

func (r *Report) hat(i int) uint8 {
	if i < len(r.Hats) {
		return r.Hats[i]
	}
	return 0
}

// Apply returns the standard-layout state the report makes under the mapping.
// Inputs the mapping does not name stay at rest.
//
// A button read from an axis is held past half travel; an axis read from a
// button or hat is 1 while it is held; a trigger read from a whole axis
// rescales -1..1 to 0..1, from a half axis ("+aN", "-aN") it takes that half.
func (m *Mapping) Apply(r Report) State {
	var s State
	var sum [NumAxes]float64
	var summed [NumAxes]bool
	for i := range m.bindings {
		b := &m.bindings[i]
		src := b.src
		var on bool // button and hat sources
		var av float64
		switch src.kind {
		case srcButton:
			on = r.button(src.index)
		case srcHat:
			on = r.hat(src.index)&src.mask != 0
		case srcAxis:
			av = r.axis(src.index)
			if src.invert {
				av = -av
			}
		}
		if !b.isAxis {
			pressed := on
			if src.kind == srcAxis {
				if src.half < 0 {
					pressed = av < -0.5
				} else {
					pressed = av > 0.5
				}
			}
			if pressed {
				s = s.SetButton(b.button, true)
			}
			continue
		}
		var v float64
		switch {
		case src.kind != srcAxis:
			if on {
				v = 1
			}
		case src.half > 0:
			v = max(av, 0)
		case src.half < 0:
			v = max(-av, 0)
		case b.axis.IsTrigger():
			v = (av + 1) / 2
		default:
			v = av
		}
		if b.halfSign != 0 {
			sum[b.axis] += v * float64(b.halfSign)
			summed[b.axis] = true
			continue
		}
		s = s.SetAxis(b.axis, v)
	}
	for a := Axis(0); a < NumAxes; a++ {
		if summed[a] {
			s = s.SetAxis(a, sum[a])
		}
	}
	return s
}
