package nsaccess

import (
	"slices"
	"unicode/utf16"
)

// AppKit counts text in UTF-16 code units and package a11y in characters.
// Every offset that comes from a client is clamped to the text first.

// Units returns the length of s in UTF-16 code units.
func Units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Chars converts a UTF-16 offset in s to a character offset, clamped to the
// text. An offset inside a surrogate pair rounds up to the next character.
func Chars(s string, units int) int {
	chars, u := 0, 0
	for _, r := range s {
		if u >= units {
			break
		}
		u += utf16.RuneLen(r)
		chars++
	}
	return chars
}

// UnitOffset converts a character offset in s to a UTF-16 offset, clamped to
// the text.
func UnitOffset(s string, chars int) int {
	u, c := 0, 0
	for _, r := range s {
		if c >= chars {
			break
		}
		u += utf16.RuneLen(r)
		c++
	}
	return u
}

// clampRange limits the UTF-16 range location, length to a text of n units.
// The arguments are NSUInteger values from a client, so they may be anything.
func clampRange(location, length uint, n int) (start, end int) {
	start = int(min(location, uint(n)))
	return start, start + int(min(length, uint(n-start)))
}

// Selection converts a client's UTF-16 range in s to character offsets.
func Selection(s string, location, length uint) (start, end int) {
	a, b := clampRange(location, length, Units(s))
	return Chars(s, a), Chars(s, b)
}

// Substring returns the part of s in a client's UTF-16 range, widened to whole
// characters.
func Substring(s string, location, length uint) string {
	a, b := Selection(s, location, length)
	r := []rune(s)
	return string(r[a:b])
}

// SelectionRange returns the UTF-16 location and length of the selection
// between two character offsets, in either order.
func SelectionRange(s string, from, to int) (location, length int) {
	a, b := UnitOffset(s, max(min(from, to), 0)), UnitOffset(s, max(from, to, 0))
	return a, b - a
}

// LineForIndex returns the line, from 0, that holds the UTF-16 offset. A line
// ends at a line feed, and before each of the offsets soft, in characters,
// where the program's layout wraps.
func LineForIndex(s string, index uint, soft ...int) int {
	a := Chars(s, int(min(index, uint(Units(s)))))
	line, c := 0, 0
	for _, r := range s {
		if c >= a {
			break
		}
		c++
		if r == '\n' || slices.Contains(soft, c) {
			line++
		}
	}
	return line
}

// RangeForLine returns the UTF-16 range of a line including its line feed. A
// line beyond the text answers an empty range at the end.
func RangeForLine(s string, line int, soft ...int) (location, length int) {
	start, at, u, c := 0, 0, 0, 0
	for _, r := range s {
		c++
		u += utf16.RuneLen(r)
		if r == '\n' || slices.Contains(soft, c) {
			if at == line {
				return start, u - start
			}
			start, at = u, at+1
		}
	}
	if at == line {
		return start, u - start
	}
	return u, 0
}

// RangeForIndex returns the UTF-16 range of the character holding the offset.
func RangeForIndex(s string, index uint) (location, length int) {
	u := 0
	for _, r := range s {
		n := utf16.RuneLen(r)
		if index < uint(u+n) {
			return u, n
		}
		u += n
	}
	return u, 0
}
