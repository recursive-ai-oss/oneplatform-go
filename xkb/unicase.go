package xkb

import "unicode"

func toLower(r rune) rune { return unicode.ToLower(r) }
func toUpper(r rune) rune { return unicode.ToUpper(r) }

// upperRune is the capital Caps Lock produces. It follows the X11 keysym
// case tables, which differ from Unicode's for a few letters: sharp s has
// the capital U+1E9E.
func upperRune(r rune) rune {
	switch r {
	case 0xdf:
		return 0x1e9e
	}
	return unicode.ToUpper(r)
}
