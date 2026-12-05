package xkb

import (
	"strings"

	"recursiveai.org/go/oneplatform/keys"
)

// Mask is a compositor's serialised modifier and layout state, as
// wl_keyboard.modifiers and the X11 XkbStateNotify event carry it.
type Mask struct {
	// Depressed, Latched and Locked are the real modifiers held, latched
	// and locked.
	Depressed, Latched, Locked ModMask
	// Group is the effective layout index.
	Group uint32
}

type held struct {
	act         *action
	mods        uint32 // modifiers this press set or locked, resolved
	wasLocked   uint32 // lock actions: modifiers already locked at press
	group       int
	interrupted bool
}

// State follows the keyboard: which modifiers are held, latched or locked
// and which layout is active, either by feeding it key events
// ([State.UpdateKey]) or the compositor's serialised state
// ([State.UpdateMask]). A State is not safe for concurrent use.
type State struct {
	km *Keymap

	base, latched, locked uint32
	baseGroup             int
	latchedGroup          int
	lockedGroup           int

	modCount [8]int
	down     map[uint32][]held
}

// NewState returns a state for km with nothing held and the first layout
// active.
func (km *Keymap) NewState() *State {
	return &State{km: km, down: map[uint32][]held{}}
}

// Keymap returns the keymap the state was made for.
func (s *State) Keymap() *Keymap { return s.km }

func (s *State) mods() uint32 { return s.base | s.latched | s.locked }

// Layout returns the effective layout index.
func (s *State) Layout() int {
	n := s.km.numLayouts
	g := (s.baseGroup + s.latchedGroup + s.lockedGroup) % n
	if g < 0 {
		g += n
	}
	return g
}

// ModMask returns the effective real modifiers.
func (s *State) ModMask() ModMask { return ModMask(s.mods()) }

// Mask returns the serialised state a compositor would send.
func (s *State) Mask() Mask {
	return Mask{Depressed: ModMask(s.base), Latched: ModMask(s.latched), Locked: ModMask(s.locked), Group: uint32(s.Layout())}
}

// UpdateMask replaces the state with a compositor's serialised state and
// forgets which keys are held. Modifier bits above the eight real
// modifiers are ignored; a Group beyond the keymap's layouts wraps.
func (s *State) UpdateMask(m Mask) {
	s.base, s.latched, s.locked = uint32(m.Depressed)&realMods, uint32(m.Latched)&realMods, uint32(m.Locked)&realMods
	s.baseGroup, s.latchedGroup = 0, 0
	s.lockedGroup = int(m.Group % uint32(s.km.numLayouts))
	s.modCount = [8]int{}
	clear(s.down)
}

// Modifiers returns the effective modifiers in the form of the keys package:
// Shift, Control, Mod1 as Alt, Mod4 as Meta, Lock as CapsLock and Mod2 as
// NumLock.
func (s *State) Modifiers() keys.Modifiers {
	m := s.mods()
	var out keys.Modifiers
	if m&uint32(ModShift) != 0 {
		out |= keys.Shift
	}
	if m&uint32(ModControl) != 0 {
		out |= keys.Control
	}
	if m&uint32(Mod1) != 0 {
		out |= keys.Alt
	}
	if m&uint32(Mod4) != 0 {
		out |= keys.Meta
	}
	if m&uint32(ModLock) != 0 {
		out |= keys.CapsLock
	}
	if m&uint32(Mod2) != 0 {
		out |= keys.NumLock
	}
	return out
}

// group returns the key's layout for the effective layout, applying the
// key's out-of-range policy (wrap, clamp or redirect).
func (s *State) keyGroup(k *kkey) (int, bool) {
	n := len(k.groups)
	if n == 0 {
		return 0, false
	}
	g := s.Layout()
	if g < n {
		return g, true
	}
	switch {
	case k.redirect > 0 && k.redirect-1 < n:
		return k.redirect - 1, true
	case k.clamp:
		return n - 1, true
	}
	return g % n, true
}

// resolveLevel returns the key's group, level and consumed modifiers under
// the current state.
func (s *State) resolveLevel(k *kkey) (g *kgroup, level int, consumed uint32) {
	gi, ok := s.keyGroup(k)
	if !ok {
		return nil, 0, 0
	}
	g = &k.groups[gi]
	level, consumed = g.levelFor(s.mods())
	return g, level, consumed
}

// Keysyms returns the keysyms the key types under the current modifiers and
// layout, or nil.
func (s *State) Keysyms(code uint32) []Keysym {
	k := s.km.key(code)
	if k == nil {
		return nil
	}
	g, level, _ := s.resolveLevel(k)
	if g == nil || level >= len(g.levels) {
		return nil
	}
	return g.levels[level]
}

// Text returns the text the key types under the current modifiers and
// layout, or "" when it types nothing. A Control chord that is not consumed
// by the key's type turns an ASCII character into its control code, and
// text that starts with a control character is dropped, so Enter, Escape and
// Ctrl+letter give "".
func (s *State) Text(code uint32) string {
	k := s.km.key(code)
	if k == nil {
		return ""
	}
	g, level, consumed := s.resolveLevel(k)
	if g == nil || level >= len(g.levels) {
		return ""
	}
	syms := g.levels[level]
	if len(syms) == 0 {
		return ""
	}
	ctrl := s.mods()&uint32(ModControl) != 0 && consumed&uint32(ModControl) == 0
	if ctrl && &k.groups[0] != g && !asciiFirst(syms) {
		// Shortcuts must work whatever the active layout: a Control chord on
		// a non-Latin layout reads the key from the first layout.
		g0 := &k.groups[0]
		l0, c0 := g0.levelFor(s.mods())
		if l0 < len(g0.levels) && len(g0.levels[l0]) > 0 {
			syms, consumed = g0.levels[l0], c0
			ctrl = consumed&uint32(ModControl) == 0
		}
	}
	// Caps Lock that the key's type did not consume capitalises the
	// character, so keys with a lower-case letter on a type that ignores
	// Lock still type capitals.
	caps := s.mods()&uint32(ModLock) != 0 && consumed&uint32(ModLock) == 0
	var sb strings.Builder
	for _, sym := range syms {
		r, ok := sym.Rune()
		if !ok {
			continue
		}
		if caps {
			r = upperRune(r)
		}
		if sb.Len() == 0 && (r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0) {
			return ""
		}
		if ctrl && ctrlMakesControl(r) {
			return "" // the chord is a control code, not text
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func asciiFirst(syms []Keysym) bool {
	r, ok := syms[0].Rune()
	return ok && r < 0x80
}

// ctrlMakesControl reports whether Control turns an ASCII character into a
// control code: the range @ to DEL (letters and the punctuation after Z),
// and the digits 2 to 8 and "/" that terminals map the same way.
func ctrlMakesControl(r rune) bool {
	return r == ' ' || r >= 0x40 && r <= 0x7f || r >= '2' && r <= '8' || r == '/'
}

// Key returns the [keys.Key] for a keycode (evdev plus 8).
func (s *State) Key(code uint32) keys.Key { return KeyFor(code) }

// UpdateKey applies a key press or release to the modifier and layout state
// and reports whether anything the application can see changed. A press of a
// key that is already down and a release of one that is not are ignored.
func (s *State) UpdateKey(code uint32, down bool) (changed bool) {
	before := [...]uint32{s.base, s.latched, s.locked, uint32(s.baseGroup), uint32(s.latchedGroup), uint32(s.lockedGroup)}
	defer func() {
		after := [...]uint32{s.base, s.latched, s.locked, uint32(s.baseGroup), uint32(s.latchedGroup), uint32(s.lockedGroup)}
		changed = before != after
	}()
	if down {
		if _, isDown := s.down[code]; isDown {
			return
		}
		s.press(code)
	} else {
		s.release(code)
	}
	return
}

func (s *State) press(code uint32) {
	k := s.km.key(code)
	var act *action
	if k != nil {
		if g, level, _ := s.resolveLevel(k); g != nil && level < len(g.actions) {
			act = g.actions[level]
		}
	}
	// Any other key press interrupts pending latches, and spends them.
	for _, hs := range s.down {
		for i := range hs {
			hs[i].interrupted = true
		}
	}
	h := held{act: act}
	switch {
	case act == nil || !act.affectsState():
		s.latched, s.latchedGroup = 0, 0
	case act.kind == actSetMods || act.kind == actLatchMods:
		h.mods = act.rmods
		s.addBase(h.mods)
		if act.kind == actSetMods {
			// A modifier key pressed while a latch is pending keeps it.
		}
	case act.kind == actLockMods:
		h.mods = act.rmods
		h.wasLocked = s.locked & h.mods
		if !act.noLock {
			s.locked |= h.mods
		}
		s.addBase(h.mods)
	case act.kind == actSetGroup || act.kind == actLatchGroup:
		if act.groupAbs {
			h.group = act.group - s.baseGroup
		} else {
			h.group = act.group
		}
		s.baseGroup += h.group
	case act.kind == actLockGroup:
		n := s.km.numLayouts
		if act.groupAbs {
			s.lockedGroup = act.group % n
		} else {
			s.lockedGroup = ((s.lockedGroup+act.group)%n + n) % n
		}
	}
	s.down[code] = append(s.down[code][:0], h)
}

func (s *State) addBase(m uint32) {
	for i := 0; i < 8; i++ {
		if m&(1<<uint(i)) != 0 {
			s.modCount[i]++
			s.base |= 1 << uint(i)
		}
	}
}

func (s *State) removeBase(m uint32) {
	for i := 0; i < 8; i++ {
		if m&(1<<uint(i)) != 0 {
			if s.modCount[i] > 0 {
				s.modCount[i]--
			}
			if s.modCount[i] == 0 {
				s.base &^= 1 << uint(i)
			}
		}
	}
}

func (s *State) release(code uint32) {
	hs, ok := s.down[code]
	if !ok {
		return
	}
	delete(s.down, code)
	for _, h := range hs {
		a := h.act
		if a == nil {
			continue
		}
		switch a.kind {
		case actSetMods:
			s.removeBase(h.mods)
			if a.clearLocks && !h.interrupted {
				s.locked &^= h.mods
			}
		case actLatchMods:
			s.removeBase(h.mods)
			if !h.interrupted {
				switch {
				case a.latchToLock && s.latched&h.mods == h.mods:
					s.latched &^= h.mods
					s.locked |= h.mods
				case a.clearLocks && s.locked&h.mods != 0:
					s.locked &^= h.mods
				default:
					s.latched |= h.mods
				}
			}
		case actLockMods:
			s.removeBase(h.mods)
			if !a.noUnlock {
				s.locked &^= h.wasLocked
			}
		case actSetGroup:
			s.baseGroup -= h.group
		case actLatchGroup:
			s.baseGroup -= h.group
			if !h.interrupted {
				if a.groupAbs {
					s.latchedGroup = a.group
				} else {
					s.latchedGroup += a.group
				}
			}
		}
	}
}
