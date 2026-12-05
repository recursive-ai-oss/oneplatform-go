package xkb

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:generate sh -c "go run ./internal/genkeysyms > keysym_table.go"

type keysymName struct {
	name string
	sym  uint32
}

type keysymRune struct {
	sym uint32
	r   rune
}

// Keysym is an X11 keysym: the symbol a key produces at one level of a
// layout. The values are those of the X Window System protocol.
type Keysym uint32

// NoSymbol is the absence of a keysym.
const NoSymbol Keysym = 0

// maxKeysym is the largest value the protocol allows (29 bits).
const maxKeysym = 0x1fffffff

// ParseKeysym looks up a keysym by its name from the X11 headers ("a",
// "Escape", "KP_7", "XF86AudioMute"), or reads "Uxxxx" and "U+xxxx"
// (Unicode), and "0xNNNN" (raw value). It reports false for anything else.
func ParseKeysym(name string) (Keysym, bool) {
	if name == "" || len(name) > 64 {
		return NoSymbol, false
	}
	if name == "NoSymbol" {
		return NoSymbol, true
	}
	i := sort.Search(len(keysymNames), func(i int) bool { return keysymNames[i].name >= name })
	if i < len(keysymNames) && keysymNames[i].name == name {
		return Keysym(keysymNames[i].sym), true
	}
	if strings.HasPrefix(name, "0x") || strings.HasPrefix(name, "0X") {
		v, err := strconv.ParseUint(name[2:], 16, 32)
		if err != nil || v > maxKeysym {
			return NoSymbol, false
		}
		return Keysym(v), true
	}
	if name[0] == 'U' || name[0] == 'u' {
		h := name[1:]
		h = strings.TrimPrefix(h, "+")
		if len(h) >= 4 && len(h) <= 6 {
			v, err := strconv.ParseUint(h, 16, 32)
			if err == nil && v <= 0x10ffff && v != 0 {
				if v < 0x100 {
					return Keysym(v), true
				}
				return Keysym(0x01000000 + v), true
			}
		}
	}
	return NoSymbol, false
}

// String returns the keysym's name from the X11 headers, or "0x" and the
// hexadecimal value when it has none.
func (k Keysym) String() string {
	i := sort.Search(len(keysymValues), func(i int) bool { return keysymValues[i].sym >= uint32(k) })
	if i < len(keysymValues) && keysymValues[i].sym == uint32(k) {
		return keysymValues[i].name
	}
	if k == NoSymbol {
		return "NoSymbol"
	}
	return "0x" + strconv.FormatUint(uint64(k), 16)
}

// Rune returns the Unicode character the keysym stands for. ok is false for
// keysyms that are not characters (modifiers, function keys, dead keys and
// NoSymbol). Control keysyms such as BackSpace and Return give their ASCII
// control code.
func (k Keysym) Rune() (r rune, ok bool) {
	switch {
	case k == NoSymbol:
		return 0, false
	case k < 0x100:
		if k >= 0x20 && k <= 0x7e || k >= 0xa0 {
			return rune(k), true
		}
		return 0, false
	case k >= 0x01000100 && k <= 0x0110ffff:
		r = rune(k - 0x01000000)
		return r, utf8.ValidRune(r)
	}
	i := sort.Search(len(keysymRunes), func(i int) bool { return keysymRunes[i].sym >= uint32(k) })
	if i < len(keysymRunes) && keysymRunes[i].sym == uint32(k) {
		return keysymRunes[i].r, true
	}
	return 0, false
}

// isKeypad reports whether k is a keypad keysym (KP_*), which selects the
// KEYPAD type for keys that name none.
func (k Keysym) isKeypad() bool { return k >= 0xff80 && k <= 0xffbd }

// toLowerUpper returns the lower and upper case forms of a keysym for the
// Latin, Latin-1 and Greek and Cyrillic ranges through Unicode, or the
// keysym itself when it has no case.
func (k Keysym) lowerUpper() (lo, up Keysym, cased bool) {
	r, ok := k.Rune()
	if !ok || r < 0x20 {
		return k, k, false
	}
	l, u := toLower(r), toUpper(r)
	if l == u {
		return k, k, false
	}
	return runeKeysym(l), runeKeysym(u), true
}

func runeKeysym(r rune) Keysym {
	if r < 0x100 {
		return Keysym(r)
	}
	return Keysym(0x01000000 + r)
}
