// Package macmenu builds native macOS menus from a neutral item tree and reads
// key combinations for menu equivalents and global hotkeys. A window's menu
// bar, the status item's menu and popup menus share it.
package macmenu

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/internal/accel"
	"recursiveai.org/go/oneplatform/keys"
)

// Mods is a set of modifier keys.
type Mods uint8

// The modifiers.
const (
	Shift Mods = 1 << iota
	Control
	Option
	Command
)

// Cocoa is the NSEventModifierFlags value (NSEvent.h).
func (m Mods) Cocoa() uint {
	var f uint
	for mod, bit := range map[Mods]uint{Shift: 1 << 17, Control: 1 << 18, Option: 1 << 19, Command: 1 << 20} {
		if m&mod != 0 {
			f |= bit
		}
	}
	return f
}

// Carbon is the modifier mask of RegisterEventHotKey (Events.h: cmdKey,
// shiftKey, optionKey, controlKey).
func (m Mods) Carbon() uint32 {
	var f uint32
	for mod, bit := range map[Mods]uint32{Command: 0x100, Shift: 0x200, Option: 0x800, Control: 0x1000} {
		if m&mod != 0 {
			f |= bit
		}
	}
	return f
}

// Chord is a parsed key combination.
type Chord struct {
	Mods Mods
	// Equivalent is the NSMenuItem key equivalent.
	Equivalent string
	// Key is the physical key, keys.KeyUnknown for a character no key of the
	// US layout makes.
	Key keys.Key
}

type named struct {
	equivalent rune
	key        keys.Key
}

// Function-key characters are those of NSEvent.h (NSUpArrowFunctionKey and
// the following).
var namedKeys = map[string]named{
	"space": {' ', keys.KeySpace}, "tab": {'\t', keys.KeyTab}, "return": {'\r', keys.KeyEnter}, "enter": {'\r', keys.KeyEnter},
	"escape": {0x1b, keys.KeyEscape}, "esc": {0x1b, keys.KeyEscape}, "backspace": {0x08, keys.KeyBackspace},
	"delete": {0xf728, keys.KeyDelete}, "del": {0xf728, keys.KeyDelete}, "insert": {0xf727, keys.KeyInsert},
	"up": {0xf700, keys.KeyArrowUp}, "down": {0xf701, keys.KeyArrowDown}, "left": {0xf702, keys.KeyArrowLeft}, "right": {0xf703, keys.KeyArrowRight},
	"home": {0xf729, keys.KeyHome}, "end": {0xf72b, keys.KeyEnd}, "pageup": {0xf72c, keys.KeyPageUp}, "pagedown": {0xf72d, keys.KeyPageDown},
	"plus": {'+', keys.KeyEqual}, "minus": {'-', keys.KeyMinus}, "equal": {'=', keys.KeyEqual}, "comma": {',', keys.KeyComma},
	"period": {'.', keys.KeyPeriod}, "slash": {'/', keys.KeySlash}, "backslash": {'\\', keys.KeyBackslash},
	"semicolon": {';', keys.KeySemicolon}, "apostrophe": {'\'', keys.KeyQuote}, "grave": {'`', keys.KeyBackquote},
	"bracketleft": {'[', keys.KeyBracketLeft}, "bracketright": {']', keys.KeyBracketRight},
}

var punctuation = map[rune]keys.Key{
	'-': keys.KeyMinus, '=': keys.KeyEqual, '[': keys.KeyBracketLeft, ']': keys.KeyBracketRight, '\\': keys.KeyBackslash,
	';': keys.KeySemicolon, '\'': keys.KeyQuote, '`': keys.KeyBackquote, ',': keys.KeyComma, '.': keys.KeyPeriod, '/': keys.KeySlash,
	'+': keys.KeyEqual, ' ': keys.KeySpace,
}

const maxChord = 64

// ParseChord reads a combination such as "Ctrl+Shift+S" or "LOGO+F5":
// modifiers joined with "+" before one key, names in any case. Alt is Option,
// MacCtrl is Control, and Cmd, Command, Meta, Super and Logo are Command.
// "Ctrl" is Command when ctrlIsCommand is set, as menu shortcuts written for
// other desktops expect, and Control otherwise.
func ParseChord(text string, ctrlIsCommand bool) (Chord, error) {
	var c Chord
	bad := func() (Chord, error) { return Chord{}, fmt.Errorf("unreadable key combination %q", text) }
	if len(text) > maxChord {
		return bad()
	}
	mods, last, ok := accel.Split(text)
	if !ok {
		return bad()
	}
	for _, m := range mods {
		switch m {
		case accel.Ctrl:
			if ctrlIsCommand {
				c.Mods |= Command
			} else {
				c.Mods |= Control
			}
		case accel.MacCtrl:
			c.Mods |= Control
		case accel.Alt:
			c.Mods |= Option
		case accel.Shift:
			c.Mods |= Shift
		case accel.Super:
			c.Mods |= Command
		default:
			return bad()
		}
	}
	if utf8.RuneCountInString(last) == 1 {
		r, _ := utf8.DecodeRuneInString(last)
		r = unicode.ToLower(r)
		if !unicode.IsPrint(r) {
			return bad()
		}
		c.Equivalent = string(r)
		switch {
		case r >= 'a' && r <= 'z':
			c.Key = keys.KeyA + keys.Key(r-'a')
		case r >= '0' && r <= '9':
			c.Key = keys.KeyDigit0 + keys.Key(r-'0')
		default:
			c.Key = punctuation[r]
		}
		return c, nil
	}
	name := strings.ToLower(last)
	if n, ok := namedKeys[name]; ok {
		c.Equivalent, c.Key = string(n.equivalent), n.key
		return c, nil
	}
	var f int
	if _, err := fmt.Sscanf(name, "f%d", &f); err == nil && f >= 1 && f <= 24 && name == fmt.Sprintf("f%d", f) {
		c.Equivalent, c.Key = string(rune(0xf704+f-1)), keys.KeyF1+keys.Key(f-1)
		return c, nil
	}
	return bad()
}

// Mnemonic removes the mnemonic markers of a menu bar label, which macOS has
// no use for: a single & is dropped and && is a literal &.
func Mnemonic(label string) string {
	var b strings.Builder
	for i := 0; i < len(label); i++ {
		if label[i] == '&' {
			if i+1 < len(label) && label[i+1] == '&' {
				i++
			} else {
				continue
			}
		}
		b.WriteByte(label[i])
	}
	return b.String()
}

// Format writes a menu item's key equivalent and its NSEventModifierFlags as a
// shortcut [ParseChord] reads back with ctrlIsCommand: Command is Ctrl and
// Control is MacCtrl. It returns "" for no equivalent.
func Format(equivalent string, flags uint) string {
	r, n := utf8.DecodeRuneInString(equivalent)
	if n == 0 || n != len(equivalent) {
		return ""
	}
	var b strings.Builder
	// An upper-case equivalent is AppKit's way of saying Shift.
	if flags&(1<<17) == 0 && unicode.IsUpper(r) {
		flags |= 1 << 17
	}
	for _, m := range []struct {
		bit  uint
		name string
	}{{1 << 18, "MacCtrl+"}, {1 << 20, "Ctrl+"}, {1 << 19, "Alt+"}, {1 << 17, "Shift+"}} {
		if flags&m.bit != 0 {
			b.WriteString(m.name)
		}
	}
	switch {
	case r >= 0xf704 && r < 0xf704+24:
		fmt.Fprintf(&b, "F%d", r-0xf704+1)
	default:
		if name, ok := keyNames[r]; ok {
			b.WriteString(name)
		} else {
			b.WriteRune(unicode.ToUpper(r))
		}
	}
	return b.String()
}

var keyNames = map[rune]string{
	' ': "Space", '\t': "Tab", '\r': "Enter", 0x1b: "Escape", 0x08: "Backspace", 0xf728: "Delete", 0xf727: "Insert",
	0xf700: "Up", 0xf701: "Down", 0xf702: "Left", 0xf703: "Right", 0xf729: "Home", 0xf72b: "End",
	0xf72c: "PageUp", 0xf72d: "PageDown",
}
