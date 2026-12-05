package xkb

import (
	"iter"

	"recursiveai.org/go/oneplatform/keys"
)

// ModMask is a set of real modifiers, bit i being modifier i of the X11
// modifier map. It is the form compositors send in wl_keyboard.modifiers.
type ModMask uint32

// The eight real modifiers.
const (
	// ModShift is the Shift modifier.
	ModShift ModMask = 1 << iota
	// ModLock is the Lock modifier (Caps Lock).
	ModLock
	// ModControl is the Control modifier.
	ModControl
	// Mod1 is conventionally Alt.
	Mod1
	// Mod2 is conventionally Num Lock.
	Mod2
	// Mod3 is rarely used.
	Mod3
	// Mod4 is conventionally Super (the Meta key of this package).
	Mod4
	// Mod5 is conventionally ISO_Level3_Shift (AltGr).
	Mod5
)

const realMods = 0xff

// Keymap is a compiled keymap: for each keycode, the keysyms and actions at
// every layout and level, and the key types that choose the level from the
// modifiers. It is immutable and safe for concurrent use; make a [State] to
// follow key events.
type Keymap struct {
	minKey, maxKey uint32
	keys           []*kkey // indexed by keycode; nil where no key
	nameToCode     map[string]uint32
	layoutNames    []string
	numLayouts     int
	types          []*ktype
	vmodNames      []string
	vmodReal       [maxVMods]uint32 // vmod i -> real modifiers
}

type kkey struct {
	name    string
	groups  []kgroup
	modmap  uint32 // real modifiers this key stands for
	vmodmap uint32 // virtual modifier bits (bit i = vmod i)
	repeats bool
	// out-of-range layout policy
	clamp    bool
	redirect int // 0 = none; otherwise layout+1
}

type kgroup struct {
	typ     *ktype
	levels  [][]Keysym
	actions []*action // per level, nil for none
}

type ktype struct {
	name    string
	mods    uint32 // resolved real modifiers the type reads
	entries []kentry
	levels  int
}

type kentry struct {
	mods     uint32 // resolved
	level    int
	preserve uint32 // resolved
}

// MinKeycode and MaxKeycode are the keymap's declared keycode range.
func (km *Keymap) MinKeycode() uint32 { return km.minKey }

// MaxKeycode is the largest keycode the keymap declares.
func (km *Keymap) MaxKeycode() uint32 { return km.maxKey }

// NumLayouts returns the number of layouts (groups): the most any key
// defines, at least 1.
func (km *Keymap) NumLayouts() int { return km.numLayouts }

// LayoutName returns the name of layout i (xkb_symbols name[GroupN]) or "".
func (km *Keymap) LayoutName(i int) string {
	if i < 0 || i >= len(km.layoutNames) {
		return ""
	}
	return km.layoutNames[i]
}

func (km *Keymap) key(code uint32) *kkey {
	if code >= uint32(len(km.keys)) {
		return nil
	}
	return km.keys[code]
}

// HasKey reports whether the keymap defines keycode code (a name in its
// keycodes section that its symbols section also describes or not).
func (km *Keymap) HasKey(code uint32) bool { return km.key(code) != nil }

// KeyName returns the XKB name of a keycode without the angle brackets
// ("AD01"), or "".
func (km *Keymap) KeyName(code uint32) string {
	if k := km.key(code); k != nil {
		return k.name
	}
	return ""
}

// KeycodeByName returns the keycode of a key name or alias such as "AD01".
func (km *Keymap) KeycodeByName(name string) (uint32, bool) {
	c, ok := km.nameToCode[name]
	return c, ok
}

// Keycodes yields every defined keycode in ascending order.
func (km *Keymap) Keycodes() iter.Seq[uint32] {
	return func(yield func(uint32) bool) {
		for c, k := range km.keys {
			if k != nil && !yield(uint32(c)) {
				return
			}
		}
	}
}

// Repeats reports whether holding keycode code should auto-repeat. A key
// repeats unless its symbols section says repeat = false or it carries a
// modifier, lock or layout action.
func (km *Keymap) Repeats(code uint32) bool {
	k := km.key(code)
	return k != nil && k.repeats
}

// NumLevels returns how many levels the key has in a layout, or 0 when the
// key or layout does not exist.
func (km *Keymap) NumLevels(code uint32, layout int) int {
	k := km.key(code)
	if k == nil || layout < 0 || layout >= len(k.groups) {
		return 0
	}
	return len(k.groups[layout].levels)
}

// KeysymsAt returns the keysyms a key produces at a layout and level (zero
// based). Most levels hold one; it returns nil for a missing key, layout or
// level. The slice is shared and must not be modified.
func (km *Keymap) KeysymsAt(code uint32, layout, level int) []Keysym {
	k := km.key(code)
	if k == nil || layout < 0 || layout >= len(k.groups) {
		return nil
	}
	g := k.groups[layout]
	if level < 0 || level >= len(g.levels) {
		return nil
	}
	return g.levels[level]
}

// KeyFor converts an XKB keycode (evdev code plus 8) to a [keys.Key]. Codes
// below 8 and unknown evdev codes give [keys.KeyUnknown].
func KeyFor(code uint32) keys.Key {
	if code < 8 || code > 0xffff {
		return keys.KeyUnknown
	}
	return keys.FromEvdev(int(code) - 8)
}

// resolve turns a mask that may include virtual-modifier bits into real
// modifiers.
func (km *Keymap) resolve(m uint32) uint32 {
	r := m & realMods
	for i := 0; i < len(km.vmodReal); i++ {
		if m&(1<<(8+uint(i))) != 0 {
			r |= km.vmodReal[i]
		}
	}
	return r
}

// levelFor picks the level of a key group for the effective real modifiers
// and also returns the modifiers the type consumed: those it reads, less the
// ones the matching entry preserves.
func (g *kgroup) levelFor(mods uint32) (level int, consumed uint32) {
	t := g.typ
	if t == nil {
		return 0, 0
	}
	mm := mods & t.mods
	for i := range t.entries {
		if t.entries[i].mods == mm {
			return t.entries[i].level, t.mods &^ t.entries[i].preserve
		}
	}
	// No entry: level one, and every modifier the type reads is consumed.
	return 0, t.mods
}
