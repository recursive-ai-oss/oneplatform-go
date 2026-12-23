package actions

import (
	"errors"
	"fmt"
	"slices"
)

// Kind is the shape of the value an action produces.
type Kind uint8

// The action kinds.
const (
	// Button is down or up, with press and release edges; its value is the
	// analog strength 0 to 1.
	Button Kind = iota
	// Axis is one axis from -1 to 1; the mouse wheel reports notches, so a
	// wheel axis can pass 1.
	Axis
	// Vector is two axes. X grows right and y grows down, like the screen and
	// a pad's sticks; a diagonal from keys has length 1.
	Vector
)

// String returns the kind's name: "Button", "Axis", "Vector".
func (k Kind) String() string {
	switch k {
	case Button:
		return "Button"
	case Axis:
		return "Axis"
	case Vector:
		return "Vector"
	}
	return fmt.Sprintf("Kind(%d)", uint8(k))
}

// ConflictPolicy says what to do with other actions that already use a source
// being assigned.
type ConflictPolicy uint8

// The conflict policies.
const (
	// Allow leaves the other actions alone: both fire. The conflicts are still
	// reported.
	Allow ConflictPolicy = iota
	// Replace takes the source away from the other actions in the same
	// context: a single-source binding that reads it is removed, and a
	// composite binding has the matching parts emptied (and is removed when
	// nothing is left).
	Replace
)

// Errors returned by the action map. Test with [errors.Is]; the wrapped
// message names the offending action, context or slot.
var (
	// ErrUnknownAction is returned for an action name the map does not hold.
	ErrUnknownAction = errors.New("actions: no such action")
	// ErrUnknownContext is returned for a context name the map does not hold.
	ErrUnknownContext = errors.New("actions: no such context")
	// ErrInvalidName is returned for a context or action name that is not
	// letters, digits and underscores starting with a letter.
	ErrInvalidName = errors.New("actions: invalid name")
	// ErrDuplicate is returned when a context or action name is already taken.
	ErrDuplicate = errors.New("actions: name already declared")
	// ErrWrongShape is returned for a binding whose shape does not suit the
	// action's kind: a button takes single sources, an axis single sources or
	// pairs, a vector quads or sticks.
	ErrWrongShape = errors.New("actions: binding shape does not suit the action")
	// ErrBadSlot is returned for a binding slot (or part) that does not exist.
	ErrBadSlot = errors.New("actions: no such binding slot")
	// ErrOutOfRange is returned for a tuning value outside its range.
	ErrOutOfRange = errors.New("actions: value out of range")
	// ErrTooMany is returned when an action would hold more than
	// [MaxBindings] bindings.
	ErrTooMany = errors.New("actions: too many bindings")
)

// MaxBindings is the most bindings one action holds.
const MaxBindings = 16

// Defaults for a new action.
const (
	// DefaultDeadZone is the dead zone of an axis or vector action: sources
	// closer to the centre read as zero.
	DefaultDeadZone = 0.15
	// DefaultThreshold is how far an analog source must go to count as held.
	DefaultThreshold = 0.5
)

// Action is one declared action and its state for the current frame. Actions
// are owned by their [Map] and update in place at every [Map.Update], so keep
// the pointer from [Map.Action] and read it each frame.
type Action struct {
	name, title string
	kind        Kind
	ctx         *context
	deadZone    float64
	threshold   float64
	bindings    []Binding
	defaults    []Binding

	held, pressed, released bool
	prevHeld                bool
	x, y                    float64
}

// Name returns the action's name, unique in the map.
func (a *Action) Name() string { return a.name }

// Title returns the text shown in a rebinding list: the name until [Tune]
// changes it.
func (a *Action) Title() string { return a.title }

// Kind returns Button, Axis or Vector.
func (a *Action) Kind() Kind { return a.kind }

// Context returns the name of the context that declares the action.
func (a *Action) Context() string { return a.ctx.name }

// DeadZone returns the dead zone: stick and axis values closer to the centre
// than this read as zero and the rest is rescaled to start from zero.
// Buttons ignore it.
func (a *Action) DeadZone() float64 { return a.deadZone }

// Threshold returns how far an analog source has to go for the action to be
// held.
func (a *Action) Threshold() float64 { return a.threshold }

// Bindings returns a copy of the current bindings in slot order.
func (a *Action) Bindings() []Binding { return slices.Clone(a.bindings) }

// Defaults returns a copy of the bindings the app declared.
func (a *Action) Defaults() []Binding { return slices.Clone(a.defaults) }

// IsDefault reports whether the bindings are the declared ones.
func (a *Action) IsDefault() bool { return slices.Equal(a.bindings, a.defaults) }

// IsActive reports whether the action's context is active.
func (a *Action) IsActive() bool { return a.ctx.active }

// Held reports whether the action is down this frame: a button is down, or an
// analog value is past the threshold.
func (a *Action) Held() bool { return a.held }

// Pressed reports whether the action went down since the last frame. A press
// shorter than a frame still counts.
func (a *Action) Pressed() bool { return a.pressed }

// Released reports whether the action went up since the last frame.
func (a *Action) Released() bool { return a.released }

// Value returns a button's strength 0 to 1, an axis's value, or a vector's x.
func (a *Action) Value() float64 { return a.x }

// X returns the value, or a vector's x.
func (a *Action) X() float64 { return a.x }

// Y returns a vector's y (down is positive); 0 for other kinds.
func (a *Action) Y() float64 { return a.y }

// Vector returns the vector value; for other kinds y is 0.
func (a *Action) Vector() (x, y float64) { return a.x, a.y }

// context is a declared group of actions that switches on and off together.
type context struct {
	name    string
	screens []string
	active  bool
	actions []*Action
}

// ContextInfo describes one declared context.
type ContextInfo struct {
	// Name is the context's name.
	Name string
	// Screens are the screens that switch the context on; empty means it is
	// on whenever screens are followed.
	Screens []string
	// Active reports whether the context is switched on.
	Active bool
}

// Map holds an app's actions: named buttons, axes and 2D vectors with default
// bindings on keyboard, mouse, gamepad and touch, grouped in contexts that a
// screen switches on and off.
//
// Declare the actions once, feed every input event to [Map.Observe], call
// [Map.Update] once per frame and read the actions. A Map is not safe for
// concurrent use; drive it from the loop that handles input.
type Map struct {
	actions   []*Action
	byName    map[string]*Action
	contexts  []*context
	ctxByName map[string]*context
	version   int
	follows   bool

	// OnUpdating, if set, is called at the start of every [Map.Update], so a
	// [Driver] that polls a device can set its values for this frame.
	OnUpdating func()
	// OnRebind, if set, is called when a rebinding capture finishes or is
	// cancelled.
	OnRebind func(RebindResult)

	rebind *RebindRequest
	policy ConflictPolicy

	dev      devices
	injected *Driver
	drivers  []*Driver
}

// New returns an empty map. It has one extra [Driver], [Map.Injected], for
// actions that scenarios, tests and live control set from outside the
// devices.
func New() *Map {
	m := &Map{byName: map[string]*Action{}, ctxByName: map[string]*context{}}
	m.dev.init()
	m.injected = m.NewDriver("injected")
	return m
}

// ValidName reports whether s is letters, digits and underscores starting with
// a letter (ASCII), which keeps names valid in other tools' action files.
func ValidName(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9', c == '_':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// ContextBuilder declares the actions of one context. [Map.Context] hands one
// to its callback. Methods return the builder so declarations chain; the first
// problem is remembered and returned by [Map.Context], which then declares
// nothing.
type ContextBuilder struct {
	name    string
	screens []string
	actions []*Action
	err     error
}

func (c *ContextBuilder) fail(err error) {
	if c.err == nil {
		c.err = err
	}
}

func (c *ContextBuilder) declare(name string, kind Kind, in []Bindable) *ContextBuilder {
	bs := make([]Binding, len(in))
	for i, b := range in {
		bs[i] = b.binding()
	}
	if !ValidName(name) {
		c.fail(fmt.Errorf("%w: action %q", ErrInvalidName, name))
		return c
	}
	for _, a := range c.actions {
		if a.name == name {
			c.fail(fmt.Errorf("%w: action %q", ErrDuplicate, name))
			return c
		}
	}
	if len(bs) > MaxBindings {
		c.fail(fmt.Errorf("%w: action %q", ErrTooMany, name))
		return c
	}
	for _, b := range bs {
		if !shapeFits(kind, b) {
			c.fail(fmt.Errorf("%w: %s action %q with %s", ErrWrongShape, kind, name, b))
			return c
		}
	}
	a := &Action{name: name, title: name, kind: kind, deadZone: DefaultDeadZone, threshold: DefaultThreshold,
		bindings: slices.Clone(bs), defaults: slices.Clone(bs)}
	c.actions = append(c.actions, a)
	return c
}

// Button declares a button. Several bindings can drive it; any of them presses
// it. Names are letters, digits and underscores starting with a letter. A
// button takes single sources: [Key], [Mouse], [Pad], [Touch] and the like.
func (c *ContextBuilder) Button(name string, bindings ...Bindable) *ContextBuilder {
	return c.declare(name, Button, bindings)
}

// Axis declares a 1D axis from single sources (a pad axis, the wheel) or
// pairs ([Pair]).
func (c *ContextBuilder) Axis(name string, bindings ...Bindable) *ContextBuilder {
	return c.declare(name, Axis, bindings)
}

// Vector declares a 2D vector from quads ([Quad], [Wasd]) or sticks
// ([LeftStick], [RightStick]).
func (c *ContextBuilder) Vector(name string, bindings ...Bindable) *ContextBuilder {
	return c.declare(name, Vector, bindings)
}

// OnScreens makes this context the active one while the named app screens are
// open (see [Map.ActivateForScreen]).
func (c *ContextBuilder) OnScreens(screens ...string) *ContextBuilder {
	c.screens = append(c.screens, screens...)
	return c
}

// TuneOption changes one setting of an action in [ContextBuilder.Tune].
type TuneOption func(*Action) error

// WithDeadZone sets the dead zone, 0 to 0.95.
func WithDeadZone(z float64) TuneOption {
	return func(a *Action) error {
		if !(z >= 0 && z <= 0.95) {
			return fmt.Errorf("%w: dead zone %v for %q is not within 0 to 0.95", ErrOutOfRange, z, a.name)
		}
		a.deadZone = z
		return nil
	}
}

// WithThreshold sets how far an analog source has to go to count as held,
// 0.05 to 1.
func WithThreshold(t float64) TuneOption {
	return func(a *Action) error {
		if !(t >= 0.05 && t <= 1) {
			return fmt.Errorf("%w: threshold %v for %q is not within 0.05 to 1", ErrOutOfRange, t, a.name)
		}
		a.threshold = t
		return nil
	}
}

// WithTitle sets the text a rebinding list shows.
func WithTitle(title string) TuneOption {
	return func(a *Action) error { a.title = title; return nil }
}

// Tune changes the tuning or list title of an action already declared in this
// context.
func (c *ContextBuilder) Tune(action string, opts ...TuneOption) *ContextBuilder {
	for _, a := range c.actions {
		if a.name == action {
			for _, o := range opts {
				if err := o(a); err != nil {
					c.fail(err)
				}
			}
			return c
		}
	}
	c.fail(fmt.Errorf("%w: %q is not declared in context %q", ErrUnknownAction, action, c.name))
	return c
}

// shapeFits reports whether b suits an action of the given kind. An empty
// binding fits every kind: it is a free slot.
func shapeFits(k Kind, b Binding) bool {
	if b.IsEmpty() && b.shape != ShapeStick {
		return true
	}
	switch k {
	case Button:
		return b.shape == ShapeOne
	case Axis:
		return b.shape == ShapeOne || b.shape == ShapePair
	}
	return b.shape == ShapeQuad || b.shape == ShapeStick
}

// Context declares a context and its actions: build calls the builder's
// methods to declare them. It fails, declaring nothing, when the name is
// invalid or taken, or an action is declared twice, is invalid or takes a
// binding of the wrong shape.
func (m *Map) Context(name string, build func(*ContextBuilder)) error {
	if !ValidName(name) {
		return fmt.Errorf("%w: context %q", ErrInvalidName, name)
	}
	if _, ok := m.ctxByName[name]; ok {
		return fmt.Errorf("%w: context %q", ErrDuplicate, name)
	}
	c := &ContextBuilder{name: name}
	if build != nil {
		build(c)
	}
	if c.err != nil {
		return c.err
	}
	for _, a := range c.actions {
		if _, ok := m.byName[a.name]; ok {
			return fmt.Errorf("%w: action %q", ErrDuplicate, a.name)
		}
	}
	ctx := &context{name: name, screens: slices.Clone(c.screens), active: true, actions: c.actions}
	for _, a := range c.actions {
		a.ctx = ctx
		m.actions = append(m.actions, a)
		m.byName[a.name] = a
	}
	m.contexts = append(m.contexts, ctx)
	m.ctxByName[name] = ctx
	if len(ctx.screens) > 0 {
		m.follows = true
	}
	return nil
}

// Action looks an action up. A typo is an error instead of silently reading
// zero: look each action up once and keep the pointer.
func (m *Map) Action(name string) (*Action, error) {
	if a, ok := m.byName[name]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknownAction, name)
}

// Lookup looks an action up without an error.
func (m *Map) Lookup(name string) (*Action, bool) {
	a, ok := m.byName[name]
	return a, ok
}

// Actions returns the declared actions in declaration order.
func (m *Map) Actions() []*Action { return slices.Clone(m.actions) }

// Contexts returns the contexts in declaration order.
func (m *Map) Contexts() []ContextInfo {
	out := make([]ContextInfo, len(m.contexts))
	for i, c := range m.contexts {
		out[i] = ContextInfo{Name: c.name, Screens: slices.Clone(c.screens), Active: c.active}
	}
	return out
}

// FollowsScreens reports whether some context names screens, so the host
// switches contexts as screens open.
func (m *Map) FollowsScreens() bool { return m.follows }

// Version increases whenever a binding changes, so a list or glyph table
// knows to refresh.
func (m *Map) Version() int { return m.version }

// Held reports whether the named action is down. An unknown name reads false;
// use [Map.Action] to tell a typo from an idle action.
func (m *Map) Held(name string) bool {
	a := m.byName[name]
	return a != nil && a.held
}

// Pressed reports whether the named action went down this frame; false for an
// unknown name.
func (m *Map) Pressed(name string) bool {
	a := m.byName[name]
	return a != nil && a.pressed
}

// Released reports whether the named action went up this frame; false for an
// unknown name.
func (m *Map) Released(name string) bool {
	a := m.byName[name]
	return a != nil && a.released
}

// Value returns a button's strength, an axis's value or a vector's x; 0 for
// an unknown name.
func (m *Map) Value(name string) float64 {
	if a := m.byName[name]; a != nil {
		return a.x
	}
	return 0
}

// Vector returns a vector action's value; zero for an unknown name.
func (m *Map) Vector(name string) (x, y float64) {
	if a := m.byName[name]; a != nil {
		return a.x, a.y
	}
	return 0, 0
}

// IsContextActive reports whether a context is switched on; false for an
// unknown name.
func (m *Map) IsContextActive(name string) bool {
	c := m.ctxByName[name]
	return c != nil && c.active
}

// SetActive switches exactly the named contexts on. Actions of the others
// read as not held and get no presses; one held when its context goes off
// reports Released at the next Update. It fails, changing nothing, when a
// name is unknown.
func (m *Map) SetActive(contexts ...string) error {
	for _, n := range contexts {
		if _, ok := m.ctxByName[n]; !ok {
			return fmt.Errorf("%w: %q", ErrUnknownContext, n)
		}
	}
	for _, c := range m.contexts {
		c.active = slices.Contains(contexts, c.name)
	}
	return nil
}

// Activate switches one context on.
func (m *Map) Activate(name string) error { return m.setOne(name, true) }

// Deactivate switches one context off.
func (m *Map) Deactivate(name string) error { return m.setOne(name, false) }

func (m *Map) setOne(name string, on bool) error {
	c, ok := m.ctxByName[name]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownContext, name)
	}
	c.active = on
	return nil
}

// ActivateForScreen follows the open screen: contexts that name screens are on
// only while one of them is open; contexts that name none stay on.
func (m *Map) ActivateForScreen(screen string) {
	for _, c := range m.contexts {
		if len(c.screens) > 0 {
			c.active = slices.Contains(c.screens, screen)
		} else {
			c.active = true
		}
	}
}

// SetKeyboardCaptured sets whether key sources are ignored because a text
// field has the keyboard. The host sets this.
func (m *Map) SetKeyboardCaptured(captured bool) {
	m.dev.captured = captured
	if captured {
		m.dev.keyLatch = [256]bool{}
	}
}

// KeyboardCaptured reports whether key sources are being ignored.
func (m *Map) KeyboardCaptured() bool { return m.dev.captured }
