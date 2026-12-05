package xkb

import (
	"fmt"
	"sort"
)

// Parse compiles XKB keymap text. See the package documentation for the
// accepted subset and the limits. Errors satisfy errors.Is(err,
// [ErrMalformed]) and are [*ParseError] values.
func Parse(text string) (*Keymap, error) {
	b, err := parseText(text)
	if err != nil {
		return nil, err
	}
	km, err := b.compile()
	if err != nil {
		return nil, err
	}
	return km, nil
}

// ParseBytes is [Parse] for a byte slice, such as the contents of the file a
// compositor shares; a trailing NUL byte, which wl_keyboard keymaps carry,
// is ignored.
func ParseBytes(text []byte) (*Keymap, error) {
	if n := len(text); n > 0 && text[n-1] == 0 {
		text = text[:n-1]
	}
	if len(text) > maxInput {
		return nil, &ParseError{Msg: "keymap text larger than the 4 MiB limit"}
	}
	return Parse(string(text))
}

func bad(format string, a ...any) error {
	return &ParseError{Msg: fmt.Sprintf(format, a...)}
}

func (b *build) compile() (*Keymap, error) {
	km := &Keymap{nameToCode: map[string]uint32{}, vmodNames: b.vmodList}

	// Keycodes: declared names, then aliases.
	var maxCode int64
	for n, c := range b.names {
		km.nameToCode[n] = c
		if int64(c) > maxCode {
			maxCode = int64(c)
		}
	}
	for a, t := range b.aliases {
		if c, ok := km.nameToCode[t]; ok {
			if _, dup := km.nameToCode[a]; !dup {
				km.nameToCode[a] = c
			}
		}
	}
	km.minKey = 8
	if b.haveMin {
		km.minKey = uint32(b.minKey)
	}
	km.maxKey = uint32(maxCode)
	if b.haveMax {
		km.maxKey = uint32(b.maxKey)
	}
	if b.haveMin && b.haveMax && b.minKey > b.maxKey {
		return nil, bad("minimum keycode %d above maximum %d", b.minKey, b.maxKey)
	}
	km.keys = make([]*kkey, km.maxKey+1)
	// Key names in a stable order so that the first name of a keycode wins.
	names := make([]string, 0, len(b.names))
	for n := range b.names {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c := b.names[n]
		if c > km.maxKey || c < km.minKey {
			continue
		}
		if km.keys[c] == nil {
			km.keys[c] = &kkey{name: n}
		}
	}

	// Types.
	typeByName := map[string]*ktype{}
	for _, d := range b.vmodDecl {
		km.vmodReal[d[0]] |= d[1] & realMods
	}

	// Modifier maps: real modifiers belong to the key, virtual ones record
	// the bit the key stands for.
	modmap := map[*rkey]uint32{}
	for _, mm := range b.modmaps {
		for _, kn := range mm.keys {
			rk := b.keyIdx[kn]
			if rk == nil {
				// A modifier_map may name a key that has no symbols.
				rk = &rkey{name: kn}
				b.keyIdx[kn] = rk
				b.keys = append(b.keys, rk)
			}
			if mm.mods&^realMods != 0 {
				rk.vmodmap |= mm.mods &^ realMods
			} else {
				modmap[rk] |= mm.mods
			}
		}
	}

	// Interprets: later duplicates replace earlier ones.
	var interps []*rinterp
	for i, ri := range b.interps {
		dup := false
		for _, rj := range b.interps[i+1:] {
			if rj.any == ri.any && rj.sym == ri.sym && rj.op == ri.op && rj.mods == ri.mods {
				dup = true
				break
			}
		}
		if !dup {
			interps = append(interps, ri)
		}
	}
	sort.SliceStable(interps, func(i, j int) bool { return !interps[i].any && interps[j].any })

	// Virtual modifiers named by modifier_map or a key's vmods take the real
	// modifiers of that key's modifier map.
	for _, rk := range b.keys {
		code, ok := km.nameToCode[rk.name]
		if !ok || code > km.maxKey || code < km.minKey {
			continue
		}
		for i := 0; i < len(km.vmodReal); i++ {
			if rk.vmodmap&(1<<(8+uint(i))) != 0 {
				km.vmodReal[i] |= modmap[rk]
			}
		}
	}

	// Interprets bind further virtual modifiers and give each level its
	// action; matching reads only real modifiers, so one pass is enough.
	type keyInfo struct {
		rk     *rkey
		code   uint32
		mm     uint32
		acts   [][]*action
		nGrp   int
		repeat bool
	}
	var infos []*keyInfo
	for _, rk := range b.keys {
		code, ok := km.nameToCode[rk.name]
		if !ok || code > km.maxKey || code < km.minKey {
			continue
		}
		infos = append(infos, &keyInfo{rk: rk, code: code, mm: modmap[rk], nGrp: rk.nGroups})
	}
	for _, ki := range infos {
		rk := ki.rk
		ki.acts = make([][]*action, rk.nGroups)
		ki.repeat = rk.hasActions // otherwise decided by the first level of the first layout
		for g := 0; g < rk.nGroups; g++ {
			rg := rk.groups[g]
			if rg == nil {
				continue
			}
			levels := expandCased(rk, rg)
			ki.acts[g] = make([]*action, len(levels))
			for l, syms := range levels {
				if g < len(rk.groups) && l < len(rg.actions) && rg.actions != nil {
					ki.acts[g][l] = rg.actions[l]
					continue
				}
				if rk.hasActions {
					continue
				}
				if len(syms) == 0 {
					continue // an empty level matches no interpret
				}
				sym := syms[0]
				ri := findInterp(interps, sym, ki.mm, l)
				if g == 0 && l == 0 {
					ki.repeat = ri == nil || ri.repeat
				}
				if ri == nil {
					continue
				}
				if ri.act != nil && ri.act.kind != actNone {
					a := *ri.act
					ki.acts[g][l] = &a
				}
				// A level-one-only interpret binds its virtual modifier from the
				// first layout's first level alone.
				if ri.vmod >= 0 && (!ri.levelOne || g == 0 && l == 0) {
					rk.vmodmap |= 1 << (8 + uint(ri.vmod))
					km.vmodReal[ri.vmod] |= ki.mm
				}
			}
		}
	}

	// Types, now that virtual modifiers have their real counterparts.
	for _, rt := range b.types {
		t := &ktype{name: rt.name, mods: km.resolve(rt.mods), levels: rt.maxLvl}
		for _, e := range rt.entries {
			real := km.resolve(e.mods)
			if e.mods != 0 && real == 0 {
				continue // bound to a virtual modifier no key provides
			}
			if real&^t.mods != 0 {
				continue // reads a modifier the type does not
			}
			if e.level >= maxLevels {
				continue
			}
			t.entries = append(t.entries, kentry{mods: real, level: e.level, preserve: km.resolve(e.preserve)})
		}
		typeByName[rt.name] = t
		km.types = append(km.types, t)
	}

	layouts := 1
	for _, ki := range infos {
		rk := ki.rk
		k := km.keys[ki.code]
		if k == nil || k.name != rk.name {
			if k == nil {
				k = &kkey{name: rk.name}
				km.keys[ki.code] = k
			} else {
				// A second name for a keycode that already has a key: the
				// symbols of an alias belong to the one key.
				k.name = rk.name
			}
		}
		k.modmap = ki.mm
		k.vmodmap = rk.vmodmap
		k.clamp = rk.clamp
		k.redirect = rk.redirect
		if rk.nGroups > layouts {
			layouts = rk.nGroups
		}
		k.groups = make([]kgroup, rk.nGroups)
		for g := 0; g < rk.nGroups; g++ {
			rg := rk.groups[g]
			if rg == nil {
				continue
			}
			levels := expandCased(rk, rg)
			tn := rg.typ
			if tn == "" {
				tn = rk.typeAll
			}
			if tn == "" {
				tn = b.defaultTypeGp[g]
			}
			if tn == "" {
				tn = b.defaultType
			}
			var t *ktype
			if tn != "" {
				t = typeByName[tn]
				if t == nil {
					return nil, bad("key <%s> uses unknown type %q", rk.name, tn)
				}
			} else {
				t = typeByName[autoTypeName(levels)]
			}
			acts := ki.acts[g]
			k.groups[g] = kgroup{typ: t, levels: levels, actions: acts}
		}
		// A key repeats if its symbols say so, else as the interpret matching
		// its first level says; a key with no interpret there repeats.
		k.repeats = ki.repeat
		if rk.hasRepeat {
			k.repeats = rk.repeat
		}
	}
	km.numLayouts = layouts
	for i := 0; i < layouts; i++ {
		km.layoutNames = append(km.layoutNames, b.groupNames[i])
	}
	// Resolve action modifiers now that every virtual modifier is bound.
	for _, k := range km.keys {
		if k == nil {
			continue
		}
		for gi := range k.groups {
			for _, a := range k.groups[gi].actions {
				if a == nil {
					continue
				}
				a.rmods = km.resolve(a.mods)
				if a.useModMapMods {
					a.rmods |= k.modmap
				}
			}
		}
	}
	return km, nil
}

// expandCased gives a key group with one cased keysym its lower and upper
// forms as two levels, as xkbcommon does for "key <A> { [ a ] }".
func expandCased(rk *rkey, rg *rgroup) [][]Keysym {
	if len(rg.levels) == 1 && len(rg.levels[0]) == 1 && rg.typ == "" && rk.typeAll == "" {
		if lo, up, ok := rg.levels[0][0].lowerUpper(); ok {
			return [][]Keysym{{lo}, {up}}
		}
	}
	return rg.levels
}

func autoTypeName(levels [][]Keysym) string {
	one := func(i int) Keysym {
		if i < len(levels) && len(levels[i]) == 1 {
			return levels[i][0]
		}
		return NoSymbol
	}
	// cased: levels i and i+1 are the lower and upper case of one letter.
	cased := func(i int) bool {
		a, aok := one(i).Rune()
		b, bok := one(i + 1).Rune()
		return aok && bok && a != b && upperRune(a) != a && toLower(b) != b
	}
	switch n := len(levels); {
	case n <= 1:
		return "ONE_LEVEL"
	case n == 2:
		if cased(0) {
			return "ALPHABETIC"
		}
		if one(0).isKeypad() || one(1).isKeypad() {
			return "KEYPAD"
		}
		return "TWO_LEVEL"
	default:
		switch {
		case cased(0) && cased(2):
			return "FOUR_LEVEL_ALPHABETIC"
		case cased(0):
			return "FOUR_LEVEL_SEMIALPHABETIC"
		case one(0).isKeypad() || one(1).isKeypad():
			return "FOUR_LEVEL_KEYPAD"
		}
		return "FOUR_LEVEL"
	}
}

// findInterp returns the first interpret that matches the keysym for a key
// with the given real-modifier map.
func findInterp(interps []*rinterp, sym Keysym, mods uint32, level int) *rinterp {
	for _, ri := range interps {
		if !ri.any && ri.sym != sym {
			continue
		}
		m := mods
		if ri.levelOne && level > 0 {
			// useModMapMods = level1: the key's modifier map counts at level one only.
			m = 0
		}
		ok := false
		switch ri.op {
		case matchAnyOrNone:
			ok = m == 0 || m&ri.mods != 0
		case matchAnyOf:
			ok = m&ri.mods != 0
		case matchNoneOf:
			ok = m&ri.mods == 0
		case matchAllOf:
			ok = m&ri.mods == ri.mods
		case matchExactly:
			ok = m == ri.mods
		}
		if ok {
			return ri
		}
	}
	return nil
}
