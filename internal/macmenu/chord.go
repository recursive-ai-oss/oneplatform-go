// Package macmenu builds native macOS menus from a neutral item tree and reads
// key combinations for menu equivalents and global hotkeys. A window's menu
// bar, the status item's menu and popup menus share it.
package macmenu

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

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
	if text == "" || len(text) > maxChord || !utf8.ValidString(text) {
		return bad()
	}
	body, last := "", text
	if i := strings.LastIndexByte(text[:len(text)-1], '+'); i >= 0 {
		body, last = text[:i], text[i+1:]
	}
	if body != "" {
		for _, m := range strings.Split(body, "+") {
			switch strings.ToLower(strings.TrimSpace(m)) {
			case "ctrl", "control":
				if ctrlIsCommand {
					c.Mods |= Command
				} else {
					c.Mods |= Control
				}
			case "macctrl":
				c.Mods |= Control
			case "alt", "option", "opt":
				c.Mods |= Option
			case "shift":
				c.Mods |= Shift
			case "cmd", "command", "meta", "super", "logo":
				c.Mods |= Command
			default:
				return bad()
			}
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
