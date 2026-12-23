package atspi

import (
	"unicode"

	"recursiveai.org/go/oneplatform/a11y"
)

// AT-SPI2 TextGranularity values (org.a11y.atspi.Text.GetStringAtOffset).
const (
	granChar      = 0
	granWord      = 1
	granSentence  = 2
	granLine      = 3
	granParagraph = 4
)

// textUnit returns the half-open character range [start, end) of the unit of
// the given granularity that contains offset. An offset outside the text, or
// an unknown granularity, yields the empty range (0, 0) and false. An offset
// equal to the length selects the empty range at the end, as screen readers
// ask for the caret position after the last character.
//
// Words run from the first character of a word to the first character of the
// next, so trailing spaces belong to the word before them; lines and
// paragraphs end after their newline; sentences end after ".", "!" or "?" and
// the spaces that follow.
func textUnit(text []rune, offset int, gran uint32) (start, end int, ok bool) {
	n := len(text)
	if offset < 0 || offset > n {
		return 0, 0, false
	}
	if offset == n {
		return n, n, gran <= granParagraph
	}
	switch gran {
	case granChar:
		return offset, offset + 1, true
	case granWord:
		for i := 0; i < n; {
			j := i
			switch {
			case text[j] == '\n':
				j++
			case isWordRune(text[j]):
				for j < n && isWordRune(text[j]) {
					j++
				}
			default:
				for j < n && !isWordRune(text[j]) && text[j] != '\n' && text[j] != ' ' && text[j] != '\t' {
					j++
				}
			}
			for j < n && (text[j] == ' ' || text[j] == '\t') {
				j++
			}
			if j == i {
				j++
			}
			if offset < j {
				return i, j, true
			}
			i = j
		}
	case granLine, granParagraph:
		start = offset
		for start > 0 && text[start-1] != '\n' {
			start--
		}
		end = offset
		for end < n && text[end] != '\n' {
			end++
		}
		if end < n {
			end++
		}
		return start, end, true
	case granSentence:
		for i := 0; i < n; {
			j := i
			for j < n && !sentenceEnd(text[j]) {
				j++
			}
			if j < n {
				j++
			}
			for j < n && unicode.IsSpace(text[j]) {
				j++
			}
			if offset < j {
				return i, j, true
			}
			i = j
		}
	}
	return 0, 0, false
}

// nodeUnit is textUnit over a node, whose laid-out lines, where it says them,
// are what a line is.
func nodeUnit(n *a11y.Node, text []rune, offset int, gran uint32) (start, end int, ok bool) {
	if gran == granLine && offset >= 0 && offset < len(text) {
		for _, l := range n.Lines {
			if offset >= l.Start && offset < l.End && l.End <= len(text) {
				return l.Start, l.End, true
			}
		}
	}
	return textUnit(text, offset, gran)
}

// sentenceEnd reports whether c ends a sentence.
func sentenceEnd(c rune) bool { return c == '.' || c == '!' || c == '?' }

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// boundaryGranularity maps the legacy AT-SPI2 TextBoundaryType (0 char, 1/2
// word start/end, 3/4 sentence start/end, 5/6 line start/end) to a
// granularity.
func boundaryGranularity(b uint32) (uint32, bool) {
	switch b {
	case 0:
		return granChar, true
	case 1, 2:
		return granWord, true
	case 3, 4:
		return granSentence, true
	case 5, 6:
		return granLine, true
	}
	return 0, false
}

// clampRange orders and clamps a character range to [0, n]. A negative end
// means the end of the text, as the Text interface's GetText defines.
func clampRange(start, end, n int) (int, int) {
	if end < 0 || end > n {
		end = n
	}
	if start < 0 {
		start = 0
	}
	if start > end {
		start = end
	}
	return start, end
}
