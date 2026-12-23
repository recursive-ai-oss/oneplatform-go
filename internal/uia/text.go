package uia

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The arithmetic of the Text pattern's ranges, over a field's text as runes
// (https://learn.microsoft.com/windows/win32/winauto/uiauto-implementingtextandtextrange).
// The platform is not told where an application wraps, so a line ends at a
// line feed and is also a paragraph; a page is the document.

// TextUnit, from uiautomationcore.h.
const (
	unitCharacter = iota
	unitFormat
	unitWord
	unitLine
	unitParagraph
	unitPage
	unitDocument
)

// TextPatternRangeEndpoint.
const (
	endpointStart = 0
	endpointEnd   = 1
)

// textSpan is a range of rune offsets, start <= end.
type textSpan struct{ start, end int }

// within keeps a range made for earlier text inside the text there is now.
func (s textSpan) within(t []rune) textSpan {
	s.start = min(max(s.start, 0), len(t))
	s.end = min(max(s.end, s.start), len(t))
	return s
}

func charClass(r rune) int {
	switch {
	case r == '\n':
		return 0
	case unicode.IsSpace(r):
		return 1
	case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_':
		return 2
	}
	return 3
}

// isBoundary reports whether a unit starts or ends at i. A word takes the
// spaces after it; a format run is the word, the next larger unit, as no
// formatting is known.
func isBoundary(t []rune, i, unit int, soft ...int) bool {
	if i <= 0 || i >= len(t) {
		return true
	}
	switch unit {
	case unitCharacter:
		return true
	case unitFormat, unitWord:
		a, b := charClass(t[i-1]), charClass(t[i])
		return a == 0 || b == 0 || b != 1 && a != b
	case unitLine:
		// soft are the offsets at which laid-out lines begin.
		return t[i-1] == '\n' || slices.Contains(soft, i)
	case unitParagraph:
		return t[i-1] == '\n'
	}
	return false
}

func boundaryAtOrBefore(t []rune, i, unit int, soft ...int) int {
	for !isBoundary(t, i, unit, soft...) {
		i--
	}
	return i
}

// boundaryAfter and boundaryBefore return the next boundary past i and false
// when i is already at that end of the text.
func boundaryAfter(t []rune, i, unit int, soft ...int) (int, bool) {
	if i >= len(t) {
		return i, false
	}
	for i++; !isBoundary(t, i, unit, soft...); i++ {
	}
	return i, true
}

func boundaryBefore(t []rune, i, unit int, soft ...int) (int, bool) {
	if i <= 0 {
		return i, false
	}
	return boundaryAtOrBefore(t, i-1, unit, soft...), true
}

// expand makes the range the one unit that holds its start. At the end of the
// text that is the last unit.
func expand(t []rune, s textSpan, unit int, soft ...int) textSpan {
	at := s.start
	if at == len(t) && at > 0 && !((unit == unitLine || unit == unitParagraph) && t[at-1] == '\n') {
		at--
	}
	start := boundaryAtOrBefore(t, at, unit, soft...)
	end, _ := boundaryAfter(t, start, unit, soft...)
	return textSpan{start, end}
}

// moveOffset steps an offset over up to count boundaries, never past limit
// going forwards, and returns how many it took.
func moveOffset(t []rune, at, unit, count, limit int, soft ...int) (int, int) {
	moved := 0
	for moved < count {
		next, ok := boundaryAfter(t, at, unit, soft...)
		if !ok || next > limit {
			break
		}
		at, moved = next, moved+1
	}
	for moved > count {
		next, ok := boundaryBefore(t, at, unit, soft...)
		if !ok {
			break
		}
		at, moved = next, moved-1
	}
	return at, moved
}

// moveRange is ITextRangeProvider::Move: an empty range moves as a caret, any
// other by whole units.
func moveRange(t []rune, s textSpan, unit, count int, soft ...int) (textSpan, int) {
	if count == 0 {
		return s, 0
	}
	if s.start == s.end {
		at, moved := moveOffset(t, s.start, unit, count, len(t), soft...)
		return textSpan{at, at}, moved
	}
	at, moved := moveOffset(t, boundaryAtOrBefore(t, s.start, unit, soft...), unit, count, len(t)-1)
	return expand(t, textSpan{at, at}, unit, soft...), moved
}

// moveEndpoint moves one end of the range, taking the other with it when they
// cross.
func moveEndpoint(t []rune, s textSpan, endpoint, unit, count int, soft ...int) (textSpan, int) {
	if endpoint == endpointStart {
		at, moved := moveOffset(t, s.start, unit, count, len(t), soft...)
		return textSpan{at, max(at, s.end)}, moved
	}
	at, moved := moveOffset(t, s.end, unit, count, len(t), soft...)
	return textSpan{min(at, s.start), at}, moved
}

// setEndpoint is MoveEndpointByRange with the other range's offset.
func setEndpoint(s textSpan, endpoint, at int) textSpan {
	if endpoint == endpointStart {
		return textSpan{at, max(at, s.end)}
	}
	return textSpan{min(at, s.start), at}
}

func (s textSpan) offset(endpoint int) int {
	if endpoint == endpointStart {
		return s.start
	}
	return s.end
}

// findText returns the first match inside the range, or the last.
func findText(t []rune, s textSpan, needle string, backward, ignoreCase bool) (textSpan, bool) {
	hay := slices.Clone(t[s.start:s.end])
	if ignoreCase {
		for i, r := range hay {
			hay[i] = unicode.ToLower(r)
		}
		needle = strings.Map(unicode.ToLower, needle)
	}
	h := string(hay)
	at := strings.Index(h, needle)
	if backward {
		at = strings.LastIndex(h, needle)
	}
	if needle == "" || at < 0 {
		return textSpan{}, false
	}
	start := s.start + utf8.RuneCountInString(h[:at])
	return textSpan{start, start + utf8.RuneCountInString(needle)}, true
}

// clipUTF16 is GetText's maxLength, which counts UTF-16 units; negative is no
// limit. A surrogate pair is never split.
func clipUTF16(t []rune, max int) string {
	if max >= 0 {
		units := 0
		for i, r := range t {
			n := 1
			if r >= 0x10000 {
				n = 2
			}
			if units+n > max {
				return string(t[:i])
			}
			units += n
		}
	}
	return string(t)
}
