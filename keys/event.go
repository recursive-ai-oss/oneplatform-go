package keys

import (
	"errors"
	"unicode/utf16"
	"unicode/utf8"
)

// EventKind says which fields of an [Event] are meaningful.
type EventKind uint8

// The event kinds.
const (
	// KeyDown is a key press or auto-repeat; Key, Modifiers and Repeat are set.
	KeyDown EventKind = iota + 1
	// KeyUp is a key release; Key and Modifiers are set.
	KeyUp
	// TextInput is committed text; Text is set.
	TextInput
	// TextComposition is an input-method pre-edit update; Text and the
	// cursor span are set. Empty Text ends the composition.
	TextComposition
)

// String returns "key_down", "key_up", "text_input" or "text_composition".
func (k EventKind) String() string {
	switch k {
	case KeyDown:
		return "key_down"
	case KeyUp:
		return "key_up"
	case TextInput:
		return "text_input"
	case TextComposition:
		return "text_composition"
	}
	return "unknown"
}

// Event is one keyboard or text event.
type Event struct {
	// Kind selects the fields below.
	Kind EventKind
	// Key is the key of a KeyDown or KeyUp.
	Key Key
	// Modifiers are the modifiers held after the event's key took effect.
	Modifiers Modifiers
	// Repeat is true for a KeyDown of a key that was already down.
	Repeat bool
	// Text is the committed string or the pre-edit string.
	Text string
	// CursorStart and CursorEnd are the pre-edit cursor span as UTF-16 code
	// unit offsets into Text; both are -1 when the input method shows no
	// cursor.
	CursorStart, CursorEnd int
}

// State tracks which keys are down and turns key transitions into events. The
// zero value has nothing down. A State is not safe for concurrent use.
// The window backends are built on it; it is exported for programs that
// host a window of their own, and for tests.
type State struct {
	down [numKeys]bool
}

// Key records a transition of k and returns its event. A down transition of a
// key that is already down is an auto-repeat. Releasing a key that is not
// down still produces a KeyUp, because platforms deliver those. The
// event's modifiers are those held after the transition: a side-agnostic
// set, so Shift stays held until both Shift keys are up. Unknown keys are
// tracked like any other.
func (s *State) Key(k Key, down bool) Event {
	if k >= numKeys {
		k = KeyUnknown
	}
	if down {
		rep := s.down[k]
		s.down[k] = true
		return Event{Kind: KeyDown, Key: k, Modifiers: s.Modifiers(), Repeat: rep}
	}
	s.down[k] = false
	return Event{Kind: KeyUp, Key: k, Modifiers: s.Modifiers()}
}

// Press returns the KeyDown and KeyUp of a complete key press.
func (s *State) Press(k Key) (down, up Event) {
	return s.Key(k, true), s.Key(k, false)
}

// Down reports whether k is held.
func (s *State) Down(k Key) bool { return k < numKeys && s.down[k] }

// Modifiers returns the held modifiers (Shift, Control, Alt, Meta). Lock
// states are platform state that key transitions alone cannot know, so they
// are never set here.
func (s *State) Modifiers() Modifiers {
	var m Modifiers
	if s.down[KeyLeftShift] || s.down[KeyRightShift] {
		m |= Shift
	}
	if s.down[KeyLeftControl] || s.down[KeyRightControl] {
		m |= Control
	}
	if s.down[KeyLeftAlt] || s.down[KeyRightAlt] {
		m |= Alt
	}
	if s.down[KeyLeftMeta] || s.down[KeyRightMeta] {
		m |= Meta
	}
	return m
}

// Errors returned by the text constructors.
var (
	// ErrEmptyText is returned by [Text] for an empty string.
	ErrEmptyText = errors.New("keys: text must not be empty")
	// ErrCursorRange is returned by [Composition] for a cursor span outside
	// the text or with its end before its start.
	ErrCursorRange = errors.New("keys: composition cursor outside the text")
	// ErrInvalidUTF8 is returned for text that is not valid UTF-8.
	ErrInvalidUTF8 = errors.New("keys: text is not valid UTF-8")
)

// Text returns a TextInput event committing text. It fails with
// [ErrEmptyText] for "" and [ErrInvalidUTF8] for malformed UTF-8.
func Text(text string) (Event, error) {
	if text == "" {
		return Event{}, ErrEmptyText
	}
	if !utf8.ValidString(text) {
		return Event{}, ErrInvalidUTF8
	}
	return Event{Kind: TextInput, Text: text}, nil
}

type compOpts struct {
	set        bool
	start, end int
}

// CompositionOption configures [Composition].
type CompositionOption func(*compOpts)

// WithCursor places the pre-edit cursor span at UTF-16 offsets start to end.
// Pass -1 for both to show no cursor.
func WithCursor(start, end int) CompositionOption {
	return func(o *compOpts) { o.set, o.start, o.end = true, start, end }
}

// Composition returns a TextComposition event for the pre-edit text. Without
// [WithCursor] the cursor sits at the end of the text. Empty text ends the
// composition and has its cursor at 0. It fails with [ErrInvalidUTF8] for
// malformed text and [ErrCursorRange] when a span is not 0 <= start <= end <=
// len(UTF-16 units of text), unless both are -1.
func Composition(text string, opts ...CompositionOption) (Event, error) {
	if !utf8.ValidString(text) {
		return Event{}, ErrInvalidUTF8
	}
	n := UTF16Len(text)
	o := compOpts{start: n, end: n}
	for _, f := range opts {
		f(&o)
	}
	if !(o.start == -1 && o.end == -1) && (o.start < 0 || o.end < o.start || o.end > n) {
		return Event{}, ErrCursorRange
	}
	return Event{Kind: TextComposition, Text: text, CursorStart: o.start, CursorEnd: o.end}, nil
}

// UTF16Len returns the number of UTF-16 code units in s, the unit input
// methods and the DOM use for cursor offsets.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
