package keys

import "strings"

// Modifiers is a set of held modifier keys and lock states. The zero value
// is the empty set.
type Modifiers uint8

// The modifier flags, in the order [Modifiers.Names] lists them.
const (
	// Shift is either Shift key.
	Shift Modifiers = 1 << iota
	// Control is either Control key.
	Control
	// Alt is either Alt key (Option on macOS).
	Alt
	// Meta is either Meta key (Windows key, Super, Command).
	Meta
	// CapsLock is the Caps Lock state.
	CapsLock
	// NumLock is the Num Lock state.
	NumLock
)

var modifierNames = [...]string{"shift", "control", "alt", "meta", "caps_lock", "num_lock"}

// Has reports whether every flag in m2 is in m.
func (m Modifiers) Has(m2 Modifiers) bool { return m&m2 == m2 }

// Names returns the set's members as lower-case names ("shift", "control",
// "alt", "meta", "caps_lock", "num_lock") in that fixed order. The result is
// never nil.
func (m Modifiers) Names() []string {
	out := make([]string, 0, len(modifierNames))
	for i, n := range modifierNames {
		if m&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

// String joins [Modifiers.Names] with "+"; the empty set is "none".
func (m Modifiers) String() string {
	if m == 0 {
		return "none"
	}
	return strings.Join(m.Names(), "+")
}

// ParseModifier returns the single modifier a name from [Modifiers.Names]
// stands for.
func ParseModifier(name string) (Modifiers, bool) {
	for i, n := range modifierNames {
		if n == name {
			return 1 << i, true
		}
	}
	return 0, false
}
