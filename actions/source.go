package actions

import (
	"fmt"
	"strings"

	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

// MouseButton is a mouse button.
type MouseButton uint8

// The mouse buttons. Back and Forward are the thumb buttons.
const (
	MouseLeft MouseButton = iota
	MouseRight
	MouseMiddle
	MouseBack
	MouseForward
	numMouseButtons
)

var mouseNames = [numMouseButtons]string{"Left", "Right", "Middle", "Back", "Forward"}

// String returns the button's name: "Left", "Middle".
func (b MouseButton) String() string {
	if b < numMouseButtons {
		return mouseNames[b]
	}
	return fmt.Sprintf("MouseButton(%d)", uint8(b))
}

// ParseMouseButton reads a button by its String name, ignoring case.
func ParseMouseButton(s string) (MouseButton, bool) {
	for i, n := range mouseNames {
		if strings.EqualFold(n, s) {
			return MouseButton(i), true
		}
	}
	return 0, false
}

// Region is the part of the window a touch source listens to.
type Region uint8

// The touch regions. Left and Right split the window at half its width, Top
// and Bottom at half its height; a touch exactly on the line belongs to Right
// and Bottom.
const (
	RegionAny Region = iota
	RegionLeft
	RegionRight
	RegionTop
	RegionBottom
	numRegions
)

var regionNames = [numRegions]string{"Any", "Left", "Right", "Top", "Bottom"}

// String returns the region's name: "Any", "Left".
func (r Region) String() string {
	if r < numRegions {
		return regionNames[r]
	}
	return fmt.Sprintf("Region(%d)", uint8(r))
}

// contains reports whether a touch at (x, y) in a w by h window is inside r.
func (r Region) contains(x, y, w, h float64) bool {
	switch r {
	case RegionLeft:
		return x < w/2
	case RegionRight:
		return x >= w/2
	case RegionTop:
		return y < h/2
	case RegionBottom:
		return y >= h/2
	}
	return true
}

// SourceKind says what kind of control a [Source] reads.
type SourceKind uint8

// The kinds of source.
const (
	// KindNone is an empty slot.
	KindNone SourceKind = iota
	// KindKey is a keyboard key, by physical position.
	KindKey
	// KindMouse is a mouse button.
	KindMouse
	// KindPadButton is a gamepad button on the standard layout; any connected
	// pad counts.
	KindPadButton
	// KindPadAxis is a gamepad stick or trigger axis in one direction.
	KindPadAxis
	// KindWheel is the mouse wheel, in notches per frame.
	KindWheel
	// KindTouch is a finger down in part of the window.
	KindTouch
)

var kindNames = [...]string{"None", "Key", "Mouse", "PadButton", "PadAxis", "Wheel", "Touch"}

// String returns the kind's name: "Key", "PadAxis".
func (k SourceKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return fmt.Sprintf("SourceKind(%d)", uint8(k))
}

// Source is one physical control an action can listen to. It is a small
// comparable value, so sources can be stored, compared for conflicts and
// written to a file. The zero value is the empty source. Make sources with
// [Key], [Mouse], [Pad], [PadAxis], [Wheel] and [Touch], or read them with
// [ParseSource].
type Source struct {
	kind SourceKind
	code uint8
	sign int8
}

// Key is a keyboard key by physical position.
func Key(k keys.Key) Source {
	if !k.Valid() {
		return Source{}
	}
	return Source{kind: KindKey, code: uint8(k)}
}

// Mouse is a mouse button.
func Mouse(b MouseButton) Source {
	if b >= numMouseButtons {
		return Source{}
	}
	return Source{kind: KindMouse, code: uint8(b)}
}

// Pad is a gamepad button on the standard layout (South is A on an Xbox pad
// and Cross on a PlayStation pad).
func Pad(b gamepad.Button) Source {
	if b >= gamepad.NumButtons {
		return Source{}
	}
	return Source{kind: KindPadButton, code: uint8(b)}
}

// PadAxis is a gamepad axis. Used as a button or in a composite it counts as
// pressed in the direction of sign; as a 1D axis action it is the value,
// inverted when sign is negative. A sign of zero or more reads as +1.
func PadAxis(a gamepad.Axis, sign int) Source {
	if a >= gamepad.NumAxes {
		return Source{}
	}
	return Source{kind: KindPadAxis, code: uint8(a), sign: signOf(sign)}
}

// Wheel is the mouse wheel in notches per frame, positive away from the user.
// horizontal selects the horizontal wheel.
func Wheel(sign int, horizontal bool) Source {
	s := Source{kind: KindWheel, sign: signOf(sign)}
	if horizontal {
		s.code = 1
	}
	return s
}

// Touch is a finger down in part of the window.
func Touch(r Region) Source {
	if r >= numRegions {
		return Source{}
	}
	return Source{kind: KindTouch, code: uint8(r)}
}

func signOf(s int) int8 {
	if s < 0 {
		return -1
	}
	return 1
}

// Kind returns the kind of control.
func (s Source) Kind() SourceKind { return s.kind }

// Code returns the control's number: the [keys.Key], [MouseButton],
// [gamepad.Button], [gamepad.Axis] or [Region] value, and for the wheel 0 for
// vertical and 1 for horizontal.
func (s Source) Code() int { return int(s.code) }

// Sign returns +1 or -1 for axes and the wheel, and 0 for other sources.
func (s Source) Sign() int { return int(s.sign) }

// IsNone reports whether the source is an empty slot.
func (s Source) IsNone() bool { return s.kind == KindNone }

// IsPad reports whether the source belongs to a gamepad, to pick a glyph set.
func (s Source) IsPad() bool { return s.kind == KindPadButton || s.kind == KindPadAxis }

// String returns the text spelling: key:Space, mouse:Left, pad:South,
// axis:LeftX+, wheel:y+, touch:Left, none. [ParseSource] reads it back.
func (s Source) String() string {
	switch s.kind {
	case KindKey:
		return "key:" + keys.Key(s.code).String()
	case KindMouse:
		return "mouse:" + MouseButton(s.code).String()
	case KindPadButton:
		return "pad:" + gamepad.Button(s.code).String()
	case KindPadAxis:
		return "axis:" + gamepad.Axis(s.code).String() + signText(s.sign)
	case KindWheel:
		w := "y"
		if s.code == 1 {
			w = "x"
		}
		return "wheel:" + w + signText(s.sign)
	case KindTouch:
		return "touch:" + Region(s.code).String()
	}
	return "none"
}

func signText(s int8) string {
	if s < 0 {
		return "-"
	}
	return "+"
}

// ParseSource reads the spelling [Source.String] writes. Names are matched
// ignoring case; surrounding space is not allowed.
func ParseSource(text string) (Source, error) {
	bad := func() (Source, error) { return Source{}, &ParseError{Text: text, What: "source"} }
	if text == "none" {
		return Source{}, nil
	}
	kind, name, ok := strings.Cut(text, ":")
	if !ok || name == "" {
		return bad()
	}
	switch kind {
	case "key":
		for k := range keys.All() {
			if strings.EqualFold(k.String(), name) {
				return Key(k), nil
			}
		}
	case "mouse":
		if b, ok := ParseMouseButton(name); ok {
			return Mouse(b), nil
		}
	case "pad":
		for b := gamepad.Button(0); b < gamepad.NumButtons; b++ {
			if strings.EqualFold(b.String(), name) {
				return Pad(b), nil
			}
		}
	case "axis", "wheel":
		base, sign := name[:len(name)-1], name[len(name)-1]
		if sign != '+' && sign != '-' {
			return bad()
		}
		n := 1
		if sign == '-' {
			n = -1
		}
		if kind == "wheel" {
			switch strings.ToLower(base) {
			case "y":
				return Wheel(n, false), nil
			case "x":
				return Wheel(n, true), nil
			}
			return bad()
		}
		for a := gamepad.Axis(0); a < gamepad.NumAxes; a++ {
			if strings.EqualFold(a.String(), base) {
				return PadAxis(a, n), nil
			}
		}
	case "touch":
		for r := Region(0); r < numRegions; r++ {
			if strings.EqualFold(r.String(), name) {
				return Touch(r), nil
			}
		}
	}
	return bad()
}

// Describe returns a short label for a binding list: "Space", "Left mouse",
// "Pad South", "Left stick left".
func (s Source) Describe() string {
	switch s.kind {
	case KindKey:
		return describeKey(keys.Key(s.code))
	case KindMouse:
		return MouseButton(s.code).String() + " mouse"
	case KindPadButton:
		return "Pad " + gamepad.Button(s.code).String()
	case KindPadAxis:
		a := gamepad.Axis(s.code)
		switch a {
		case gamepad.LeftX, gamepad.RightX:
			side := "Left"
			if a == gamepad.RightX {
				side = "Right"
			}
			if s.sign < 0 {
				return side + " stick left"
			}
			return side + " stick right"
		case gamepad.LeftY, gamepad.RightY:
			side := "Left"
			if a == gamepad.RightY {
				side = "Right"
			}
			if s.sign < 0 {
				return side + " stick up"
			}
			return side + " stick down"
		}
		name := "Left trigger"
		if a == gamepad.RightTrigger {
			name = "Right trigger"
		}
		if s.sign < 0 {
			name += " (inverted)"
		}
		return name
	case KindWheel:
		switch {
		case s.code == 0 && s.sign > 0:
			return "Wheel up"
		case s.code == 0:
			return "Wheel down"
		case s.sign > 0:
			return "Wheel right"
		}
		return "Wheel left"
	case KindTouch:
		if Region(s.code) == RegionAny {
			return "Touch"
		}
		return "Touch " + strings.ToLower(Region(s.code).String())
	}
	return "None"
}

// describeKey spells a key for people: letters as they are, "Digit1" as "1",
// "ArrowLeft" as "Left", other names with a space before each capital.
func describeKey(k keys.Key) string {
	n := k.String()
	switch {
	case strings.HasPrefix(n, "Digit") && len(n) == 6:
		return n[5:]
	case strings.HasPrefix(n, "Arrow"):
		return n[5:]
	}
	var b strings.Builder
	for i, r := range n {
		if i > 0 && r >= 'A' && r <= 'Z' && n[i-1] >= 'a' && n[i-1] <= 'z' {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Shape is the arrangement of a [Binding].
type Shape uint8

// The binding shapes.
const (
	// ShapeOne is one source: a button takes it as pressed, a 1D axis reads
	// its value.
	ShapeOne Shape = iota
	// ShapePair is two sources for a 1D axis: the first pulls it to -1, the
	// second to +1.
	ShapePair
	// ShapeQuad is four sources for a 2D vector: left, right, up, down (y
	// grows downward, like the screen).
	ShapeQuad
	// ShapeStick is a pad stick as a 2D vector; part 0 is the stick's X axis.
	ShapeStick
)

var shapeNames = [...]string{"One", "Pair", "Quad", "Stick"}

// String returns the shape's name: "One", "Quad".
func (s Shape) String() string {
	if int(s) < len(shapeNames) {
		return shapeNames[s]
	}
	return fmt.Sprintf("Shape(%d)", uint8(s))
}

// Binding is what one slot of an action listens to: a single source or a
// composite (two keys making an axis, WASD making a vector, a stick). It is a
// comparable value. The zero value is an empty single source.
type Binding struct {
	shape Shape
	parts [4]Source
}

// Bindable is a [Source] or a [Binding]: anything that can fill an action's
// binding slot. A bare source declares a single-source binding.
type Bindable interface{ binding() Binding }

func (s Source) binding() Binding  { return Single(s) }
func (b Binding) binding() Binding { return b }

// Single returns a binding of one source.
func Single(s Source) Binding { return Binding{shape: ShapeOne, parts: [4]Source{s}} }

// Pair returns a binding of two sources making a 1D axis: negative gives -1,
// positive gives +1.
func Pair(negative, positive Source) Binding {
	return Binding{shape: ShapePair, parts: [4]Source{negative, positive}}
}

// Quad returns a binding of four sources making a 2D vector. Up is -y and
// down is +y.
func Quad(left, right, up, down Source) Binding {
	return Binding{shape: ShapeQuad, parts: [4]Source{left, right, up, down}}
}

// Keys returns four keys making a vector: left, right, up, down.
func Keys(left, right, up, down keys.Key) Binding {
	return Quad(Key(left), Key(right), Key(up), Key(down))
}

// Pads returns four pad buttons making a vector: left, right, up, down.
func Pads(left, right, up, down gamepad.Button) Binding {
	return Quad(Pad(left), Pad(right), Pad(up), Pad(down))
}

// Stick returns a pad stick as a vector, the right one when right is true.
func Stick(right bool) Binding {
	x := gamepad.LeftX
	if right {
		x = gamepad.RightX
	}
	return Binding{shape: ShapeStick, parts: [4]Source{PadAxis(x, 1)}}
}

// The common bindings.
var (
	// Wasd is W, A, S, D as a vector, by key position so it works on other
	// layouts too.
	Wasd = Keys(keys.KeyA, keys.KeyD, keys.KeyW, keys.KeyS)
	// Arrows is the arrow keys as a vector.
	Arrows = Keys(keys.KeyArrowLeft, keys.KeyArrowRight, keys.KeyArrowUp, keys.KeyArrowDown)
	// DPad is the pad's d-pad as a vector.
	DPad = Pads(gamepad.DPadLeft, gamepad.DPadRight, gamepad.DPadUp, gamepad.DPadDown)
	// LeftStick is the left stick as a vector.
	LeftStick = Stick(false)
	// RightStick is the right stick as a vector.
	RightStick = Stick(true)
)

// Shape returns the binding's arrangement.
func (b Binding) Shape() Shape { return b.shape }

// PartCount returns how many sources the shape has: 1, 2, 4 or 1.
func (b Binding) PartCount() int {
	switch b.shape {
	case ShapePair:
		return 2
	case ShapeQuad:
		return 4
	}
	return 1
}

// Part returns one source of the binding: 0 for a single source or a stick,
// 0 to 1 for a pair, 0 to 3 (left, right, up, down) for a quad. An index out
// of range gives the empty source.
func (b Binding) Part(i int) Source {
	if i < 0 || i >= b.PartCount() {
		return Source{}
	}
	return b.parts[i]
}

// With returns a copy with one part replaced. An index out of range returns
// the binding unchanged. A stick has no replaceable part; replacing its part
// 0 gives a single-source binding.
func (b Binding) With(part int, s Source) Binding {
	if part < 0 || part >= b.PartCount() {
		return b
	}
	if b.shape == ShapeStick {
		return Single(s)
	}
	b.parts[part] = s
	return b
}

// IsEmpty reports whether every part is empty.
func (b Binding) IsEmpty() bool {
	for i := 0; i < b.PartCount(); i++ {
		if !b.parts[i].IsNone() {
			return false
		}
	}
	return true
}

// Uses reports whether any part reads exactly s. A stick uses both
// directions of both of its axes.
func (b Binding) Uses(s Source) bool {
	if s.IsNone() {
		return false
	}
	if b.shape == ShapeStick {
		if s.kind != KindPadAxis {
			return false
		}
		x := gamepad.Axis(b.parts[0].code)
		return gamepad.Axis(s.code) == x || gamepad.Axis(s.code) == x+1
	}
	for i := 0; i < b.PartCount(); i++ {
		if b.parts[i] == s {
			return true
		}
	}
	return false
}

// String returns the file spelling: a source, pair(a,b), quad(l,r,u,d), or
// stick:left and stick:right. [ParseBinding] reads it back.
func (b Binding) String() string {
	switch b.shape {
	case ShapePair:
		return "pair(" + b.parts[0].String() + "," + b.parts[1].String() + ")"
	case ShapeQuad:
		return "quad(" + b.parts[0].String() + "," + b.parts[1].String() + "," + b.parts[2].String() + "," + b.parts[3].String() + ")"
	case ShapeStick:
		if gamepad.Axis(b.parts[0].code) == gamepad.RightX {
			return "stick:right"
		}
		return "stick:left"
	}
	return b.parts[0].String()
}

// Describe returns a short label for a binding list, such as "W A S D" for a
// quad (up, left, down, right), "A / D" for a pair, "Left stick" or "Space".
func (b Binding) Describe() string {
	switch b.shape {
	case ShapePair:
		return b.parts[0].Describe() + " / " + b.parts[1].Describe()
	case ShapeQuad:
		p := b.parts
		return p[2].Describe() + " " + p[0].Describe() + " " + p[3].Describe() + " " + p[1].Describe()
	case ShapeStick:
		if gamepad.Axis(b.parts[0].code) == gamepad.RightX {
			return "Right stick"
		}
		return "Left stick"
	}
	return b.parts[0].Describe()
}

// ParseBinding reads the spelling [Binding.String] writes.
func ParseBinding(text string) (Binding, error) {
	bad := &ParseError{Text: text, What: "binding"}
	switch text {
	case "stick:left":
		return LeftStick, nil
	case "stick:right":
		return RightStick, nil
	}
	for _, f := range [...]struct {
		prefix string
		n      int
	}{{"pair(", 2}, {"quad(", 4}} {
		if !strings.HasPrefix(text, f.prefix) || !strings.HasSuffix(text, ")") {
			continue
		}
		items := strings.Split(text[len(f.prefix):len(text)-1], ",")
		if len(items) != f.n {
			return Binding{}, bad
		}
		var b Binding
		b.shape = ShapePair
		if f.n == 4 {
			b.shape = ShapeQuad
		}
		for i, it := range items {
			s, err := ParseSource(it)
			if err != nil {
				return Binding{}, bad
			}
			b.parts[i] = s
		}
		return b, nil
	}
	s, err := ParseSource(text)
	if err != nil {
		return Binding{}, bad
	}
	return Single(s), nil
}

// ParseError is the error a parser returns for text that is not a source or a
// binding.
type ParseError struct {
	// Text is the rejected text.
	Text string
	// What names what was expected: "source" or "binding".
	What string
}

// Error implements error.
func (e *ParseError) Error() string {
	t := e.Text
	if len(t) > 64 {
		t = t[:64] + "..."
	}
	return fmt.Sprintf("actions: %q is not a %s", t, e.What)
}
