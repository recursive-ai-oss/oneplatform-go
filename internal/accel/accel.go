// Package accel splits key combinations and menu labels the one way every menu
// and hotkey implementation reads them.
package accel

import (
	"strings"
	"unicode/utf8"
)

// Mod is a modifier word of a combination.
type Mod uint8

// The modifiers.
const (
	Ctrl Mod = iota
	Alt
	Shift
	Super
	MacCtrl
	Num
)

var mods = map[string]Mod{
	"ctrl": Ctrl, "control": Ctrl, "alt": Alt, "option": Alt, "opt": Alt, "shift": Shift,
	"super": Super, "meta": Super, "win": Super, "logo": Super, "cmd": Super, "command": Super,
	"macctrl": MacCtrl, "num": Num,
}

// MaxLen is the longest combination read, in bytes.
const MaxLen = 128

// Split reads "Ctrl+Shift+S": modifier words in any case joined with "+" before
// one key, which is returned as written without surrounding space. A trailing
// "+" is the plus key itself. It reports false for an empty, over-long or
// non-UTF-8 text, an unknown modifier or a missing key.
func Split(text string) (list []Mod, key string, ok bool) {
	if text == "" || len(text) > MaxLen || !utf8.ValidString(text) {
		return nil, "", false
	}
	body, last := "", text
	if i := strings.LastIndexByte(text[:len(text)-1], '+'); i >= 0 {
		body, last = text[:i], text[i+1:]
		if body == "" {
			return nil, "", false
		}
	}
	if body != "" {
		for _, w := range strings.Split(body, "+") {
			m, known := mods[strings.ToLower(strings.TrimSpace(w))]
			if !known {
				return nil, "", false
			}
			list = append(list, m)
		}
	}
	if t := strings.TrimSpace(last); t != "" {
		last = t
	}
	if last != "+" && strings.HasSuffix(last, "+") {
		return nil, "", false
	}
	return list, last, true
}

// PlainLabel removes the mnemonic markers of a menu label: a single & is
// dropped and && is a literal &.
func PlainLabel(label string) string {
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
