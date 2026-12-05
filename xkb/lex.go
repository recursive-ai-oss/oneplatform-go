package xkb

import (
	"fmt"
	"strconv"
	"unicode/utf8"
)

type tokKind uint8

const (
	tEOF     tokKind = iota
	tIdent           // identifier or keyword
	tKeyName         // <NAME>
	tString          // "text"
	tInt             // 123, 0x7f
	tFloat           // 1.5 (accepted, unused)
	tPunct           // one of { } [ ] ( ) ; , = + - ! ~ . / * |
)

type token struct {
	kind      tokKind
	text      string
	num       int64
	line, col int
}

type lexer struct {
	src       string
	pos       int
	line, col int
}

func newLexer(src string) *lexer { return &lexer{src: src, line: 1, col: 1} }

func (l *lexer) errf(line, col int, format string, a ...any) error {
	return &ParseError{Line: line, Col: col, Msg: fmt.Sprintf(format, a...)}
}

func (l *lexer) advance(n int) {
	for i := 0; i < n; i++ {
		if l.src[l.pos+i] == '\n' {
			l.line++
			l.col = 1
		} else {
			l.col++
		}
	}
	l.pos += n
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// next returns the next token. Comments (// and #, to end of line, and
// /* */) and white space are skipped.
func (l *lexer) next() (token, error) {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\v' || c == '\f':
			l.advance(1)
			continue
		case c == '#' || (c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '/'):
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.advance(1)
			}
			continue
		case c == '/' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '*':
			line, col := l.line, l.col
			l.advance(2)
			for {
				if l.pos+1 >= len(l.src) {
					return token{}, l.errf(line, col, "unterminated comment")
				}
				if l.src[l.pos] == '*' && l.src[l.pos+1] == '/' {
					l.advance(2)
					break
				}
				l.advance(1)
			}
			continue
		}
		break
	}
	t := token{line: l.line, col: l.col}
	if l.pos >= len(l.src) {
		t.kind = tEOF
		return t, nil
	}
	c := l.src[l.pos]
	switch {
	case isIdentStart(c):
		s := l.pos
		for l.pos < len(l.src) && (isIdentStart(l.src[l.pos]) || isDigit(l.src[l.pos])) {
			l.advance(1)
		}
		t.kind, t.text = tIdent, l.src[s:l.pos]
	case isDigit(c) || (c == '.' && l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1])):
		s := l.pos
		isFloat := false
		if c == '0' && l.pos+1 < len(l.src) && (l.src[l.pos+1] == 'x' || l.src[l.pos+1] == 'X') {
			l.advance(2)
			for l.pos < len(l.src) && isHex(l.src[l.pos]) {
				l.advance(1)
			}
		} else {
			for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '.') {
				if l.src[l.pos] == '.' {
					isFloat = true
				}
				l.advance(1)
			}
		}
		t.text = l.src[s:l.pos]
		if isFloat {
			t.kind = tFloat
			return t, nil
		}
		v, err := strconv.ParseInt(t.text, 0, 64)
		if err != nil || v > 1<<40 {
			return token{}, l.errf(t.line, t.col, "number %q out of range", t.text)
		}
		t.kind, t.num = tInt, v
	case c == '"':
		l.advance(1)
		var out []byte
		for {
			if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
				return token{}, l.errf(t.line, t.col, "unterminated string")
			}
			ch := l.src[l.pos]
			if ch == '"' {
				l.advance(1)
				break
			}
			if ch == '\\' {
				if l.pos+1 >= len(l.src) {
					return token{}, l.errf(t.line, t.col, "unterminated string")
				}
				e := l.src[l.pos+1]
				l.advance(2)
				switch e {
				case 'n':
					out = append(out, '\n')
				case 't':
					out = append(out, '\t')
				case 'r':
					out = append(out, '\r')
				case '\\', '"':
					out = append(out, e)
				case '0', '1', '2', '3', '4', '5', '6', '7':
					v := int(e - '0')
					for i := 0; i < 2 && l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '7'; i++ {
						v = v*8 + int(l.src[l.pos]-'0')
						l.advance(1)
					}
					out = append(out, byte(v))
				default:
					return token{}, l.errf(l.line, l.col, "unknown escape \\%c", e)
				}
			} else {
				out = append(out, ch)
				l.advance(1)
			}
			if len(out) > maxString {
				return token{}, l.errf(t.line, t.col, "string longer than %d bytes", maxString)
			}
		}
		t.kind, t.text = tString, string(out)
	case c == '<':
		s := l.pos + 1
		e := s
		for e < len(l.src) && l.src[e] != '>' && l.src[e] != '\n' && e-s <= maxKeyName {
			e++
		}
		if e >= len(l.src) || l.src[e] != '>' || e-s > maxKeyName {
			return token{}, l.errf(t.line, t.col, "malformed key name")
		}
		t.kind, t.text = tKeyName, l.src[s:e]
		l.advance(e + 1 - l.pos)
	case c >= utf8.RuneSelf || c < 0x20 && c != '\t':
		return token{}, l.errf(t.line, t.col, "unexpected byte 0x%02x", c)
	default:
		switch c {
		case '{', '}', '[', ']', '(', ')', ';', ',', '=', '+', '-', '!', '~', '.', '/', '*', '|':
			t.kind, t.text = tPunct, string(c)
			l.advance(1)
		default:
			return token{}, l.errf(t.line, t.col, "unexpected character %q", c)
		}
	}
	return t, nil
}

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
