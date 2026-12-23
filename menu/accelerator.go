package menu

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/internal/accel"
	"recursiveai.org/go/oneplatform/keys"
)

// ErrAccelerator is matched by the errors of [ParseAccelerator].
var ErrAccelerator = errors.New("menu: unreadable key combination")

// Accelerator is a key combination.
type Accelerator struct {
	// Modifiers are those held. keys.Control is written "Ctrl", which macOS
	// reads as Command in menus; keys.Meta is "Super".
	Modifiers keys.Modifiers
	// MacControl is the Control key of macOS ("MacCtrl"), for a shortcut that
	// must not become Command there.
	MacControl bool
	// Key is the physical key, named by its place on a US keyboard.
	Key keys.Key
}

var named = map[string]keys.Key{
	"space": keys.KeySpace, "tab": keys.KeyTab, "return": keys.KeyEnter, "enter": keys.KeyEnter,
	"escape": keys.KeyEscape, "esc": keys.KeyEscape, "backspace": keys.KeyBackspace,
	"delete": keys.KeyDelete, "del": keys.KeyDelete, "insert": keys.KeyInsert,
	"up": keys.KeyArrowUp, "down": keys.KeyArrowDown, "left": keys.KeyArrowLeft, "right": keys.KeyArrowRight,
	"home": keys.KeyHome, "end": keys.KeyEnd, "pageup": keys.KeyPageUp, "pagedown": keys.KeyPageDown,
	"plus": keys.KeyEqual, "+": keys.KeyEqual, "minus": keys.KeyMinus, "-": keys.KeyMinus,
	"equal": keys.KeyEqual, "=": keys.KeyEqual, "comma": keys.KeyComma, ",": keys.KeyComma,
	"period": keys.KeyPeriod, ".": keys.KeyPeriod, "slash": keys.KeySlash, "/": keys.KeySlash,
	"backslash": keys.KeyBackslash, "\\": keys.KeyBackslash, "semicolon": keys.KeySemicolon, ";": keys.KeySemicolon,
	"apostrophe": keys.KeyQuote, "'": keys.KeyQuote, "grave": keys.KeyBackquote, "`": keys.KeyBackquote,
	"bracketleft": keys.KeyBracketLeft, "[": keys.KeyBracketLeft,
	"bracketright": keys.KeyBracketRight, "]": keys.KeyBracketRight,
}

// ParseAccelerator reads a combination such as "Ctrl+Shift+S", "Alt+F4" or
// "Ctrl++": modifiers (Ctrl, Alt, Shift, Super, MacCtrl and their usual other
// names) joined with "+" before one key, in any case. The key is a letter, a
// digit, a punctuation mark of the US layout, F1 to F24, or one of Space, Tab,
// Enter, Escape, Backspace, Delete, Insert, Up, Down, Left, Right, Home, End,
// PageUp, PageDown, Plus, Minus, Equal, Comma, Period, Slash, Backslash,
// Semicolon, Apostrophe, Grave, BracketLeft and BracketRight. The error matches
// [ErrAccelerator].
func ParseAccelerator(text string) (Accelerator, error) {
	var a Accelerator
	bad := func() (Accelerator, error) { return Accelerator{}, fmt.Errorf("%w: %.80q", ErrAccelerator, text) }
	mods, key, ok := accel.Split(text)
	if !ok {
		return bad()
	}
	for _, m := range mods {
		switch m {
		case accel.Ctrl:
			a.Modifiers |= keys.Control
		case accel.Alt:
			a.Modifiers |= keys.Alt
		case accel.Shift:
			a.Modifiers |= keys.Shift
		case accel.Super:
			a.Modifiers |= keys.Meta
		case accel.MacCtrl:
			a.MacControl = true
		default:
			return bad()
		}
	}
	name := strings.ToLower(key)
	if k, ok := named[name]; ok {
		a.Key = k
		return a, nil
	}
	if r, n := utf8.DecodeRuneInString(name); n == len(name) {
		switch {
		case r >= 'a' && r <= 'z':
			a.Key = keys.KeyA + keys.Key(r-'a')
		case unicode.IsDigit(r) && r < utf8.RuneSelf:
			a.Key = keys.KeyDigit0 + keys.Key(r-'0')
		default:
			return bad()
		}
		return a, nil
	}
	if rest, ok := strings.CutPrefix(name, "f"); ok {
		if f, err := strconv.Atoi(rest); err == nil && f >= 1 && f <= 24 && rest == strconv.Itoa(f) {
			a.Key = keys.KeyF1 + keys.Key(f-1)
			return a, nil
		}
	}
	return bad()
}

// String returns the combination in the spelling [ParseAccelerator] reads.
func (a Accelerator) String() string {
	var b strings.Builder
	if a.MacControl {
		b.WriteString("MacCtrl+")
	}
	for _, m := range []struct {
		bit  keys.Modifiers
		name string
	}{{keys.Control, "Ctrl+"}, {keys.Alt, "Alt+"}, {keys.Shift, "Shift+"}, {keys.Meta, "Super+"}} {
		if a.Modifiers&m.bit != 0 {
			b.WriteString(m.name)
		}
	}
	b.WriteString(keyName(a.Key))
	return b.String()
}

var keyNames = map[keys.Key]string{
	keys.KeySpace: "Space", keys.KeyTab: "Tab", keys.KeyEnter: "Enter", keys.KeyEscape: "Escape",
	keys.KeyBackspace: "Backspace", keys.KeyDelete: "Delete", keys.KeyInsert: "Insert",
	keys.KeyArrowUp: "Up", keys.KeyArrowDown: "Down", keys.KeyArrowLeft: "Left", keys.KeyArrowRight: "Right",
	keys.KeyHome: "Home", keys.KeyEnd: "End", keys.KeyPageUp: "PageUp", keys.KeyPageDown: "PageDown",
	keys.KeyMinus: "-", keys.KeyEqual: "=", keys.KeyComma: ",", keys.KeyPeriod: ".", keys.KeySlash: "/",
	keys.KeyBackslash: "\\", keys.KeySemicolon: ";", keys.KeyQuote: "'", keys.KeyBackquote: "`",
	keys.KeyBracketLeft: "[", keys.KeyBracketRight: "]",
}

func keyName(k keys.Key) string {
	switch {
	case k >= keys.KeyA && k <= keys.KeyZ:
		return string(rune('A' + int(k-keys.KeyA)))
	case k >= keys.KeyDigit0 && k <= keys.KeyDigit9:
		return string(rune('0' + int(k-keys.KeyDigit0)))
	case k >= keys.KeyF1 && k <= keys.KeyF24:
		return "F" + strconv.Itoa(int(k-keys.KeyF1)+1)
	}
	return keyNames[k]
}
