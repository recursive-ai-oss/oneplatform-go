package keys

import (
	"iter"
)

// Key identifies a physical key position. The zero value is [KeyUnknown].
// Keys follow the W3C UI Events code values, with "Keypad" in place of
// "Numpad", "Left" and "Right" placed before Shift, Control, Alt and Meta,
// and "Menu" for ContextMenu.
type Key uint8

// KeyUnknown is the key for a native code that has no counterpart.
const KeyUnknown Key = 0

// Valid reports whether k is a defined key other than [KeyUnknown].
func (k Key) Valid() bool { return k != KeyUnknown && k < numKeys }

// String returns the key's name, for example "A", "Digit1" or "LeftShift".
// It returns "Unknown" for [KeyUnknown] and for values outside the table.
func (k Key) String() string {
	if k >= numKeys {
		return "Unknown"
	}
	return keyNames[k]
}

// IsModifier reports whether k is one of the Shift, Control, Alt or Meta keys.
func (k Key) IsModifier() bool { return k.Modifier() != 0 }

// Modifier returns the modifier k belongs to, or 0. Caps Lock and Num Lock
// are lock keys, not held modifiers, so they report 0 here.
func (k Key) Modifier() Modifiers {
	switch k {
	case KeyLeftShift, KeyRightShift:
		return Shift
	case KeyLeftControl, KeyRightControl:
		return Control
	case KeyLeftAlt, KeyRightAlt:
		return Alt
	case KeyLeftMeta, KeyRightMeta:
		return Meta
	}
	return 0
}

// ParseKey returns the key called name, as [Key.String] spells it. An
// unrecognised name yields [KeyUnknown] and false.
func ParseKey(name string) (Key, bool) {
	for k := Key(1); k < numKeys; k++ {
		if keyNames[k] == name {
			return k, true
		}
	}
	return KeyUnknown, false
}

// All yields every defined key except [KeyUnknown], in a fixed order.
func All() iter.Seq[Key] {
	return func(yield func(Key) bool) {
		for k := Key(1); k < numKeys; k++ {
			if !yield(k) {
				return
			}
		}
	}
}

// FromEvdev returns the key for a Linux input event code (KEY_* in
// linux/input-event-codes.h). Codes outside the table give [KeyUnknown].
func FromEvdev(code int) Key { return lookup(evdevToKey[:], code) }

// Evdev returns k's Linux input event code, or -1 when it has none. The X11
// and XKB keycode is this value plus 8.
func (k Key) Evdev() int {
	if k >= numKeys || keyToEvdev[k] == 0 {
		return -1
	}
	return int(keyToEvdev[k])
}

// FromWindowsVK returns the key for a Win32 virtual-key code delivered
// without a scan code. Side-specific modifier codes (VK_LSHIFT and the like)
// are mapped; the generic VK_SHIFT, VK_CONTROL and VK_MENU are not, because
// they do not say which side was pressed (use [FromWindowsScan] for those).
func FromWindowsVK(code int) Key { return lookup(windowsVKToKey[:], code) }

// FromWindowsScan returns the key for a set-1 make scan code. extended is
// true when the code carried the E0 prefix (the KF_EXTENDED flag of
// WM_KEYDOWN's lParam).
func FromWindowsScan(code int, extended bool) Key {
	if extended {
		return lookup(windowsScanExtToKey[:], code)
	}
	return lookup(windowsScanToKey[:], code)
}

// WindowsScan returns k's set-1 make scan code and whether it carries the E0
// prefix. ok is false when k has no scan code.
func (k Key) WindowsScan() (code int, extended, ok bool) {
	if k >= numKeys || keyToWindowsScan[k] == 0 {
		return 0, false, false
	}
	v := keyToWindowsScan[k]
	return int(v & 0xff), v&0x100 != 0, true
}

// FromMacVK returns the key for an Apple virtual key code (kVK_*, ANSI
// positions, as NSEvent.keyCode reports it).
func FromMacVK(code int) Key { return lookup(macToKey[:], code) }

// MacVK returns k's Apple virtual key code, or -1 when it has none.
func (k Key) MacVK() int {
	if k >= numKeys || keyToMac[k] == 0 {
		return -1
	}
	return int(keyToMac[k]) - 1
}

// FromHIDUsage returns the key for a usage id on the USB HID keyboard page
// (0x07), as iOS and USB keyboards report it.
func FromHIDUsage(usage int) Key { return lookup(hidToKey[:], usage) }

// FromAndroid returns the key for an android.view.KeyEvent key code.
func FromAndroid(code int) Key { return lookup(androidToKey[:], code) }

// FromDOMCode returns the key for a KeyboardEvent.code value. It accepts the
// W3C spelling: "Numpad" for keypad keys, "ShiftLeft" for the left Shift key
// and "ContextMenu" for [KeyMenu]. Unknown strings give [KeyUnknown].
func FromDOMCode(code string) Key {
	if k, ok := domIndex[code]; ok {
		return k
	}
	return KeyUnknown
}

// DOMCode returns k's KeyboardEvent.code value, or "" for [KeyUnknown].
func (k Key) DOMCode() string {
	if k >= numKeys {
		return ""
	}
	return keyToDOM[k]
}

var domIndex = func() map[string]Key {
	m := make(map[string]Key, numKeys)
	for k := Key(1); k < numKeys; k++ {
		if c := keyToDOM[k]; c != "" {
			m[c] = k
		}
	}
	return m
}()

func lookup(table []Key, code int) Key {
	if code < 0 || code >= len(table) {
		return KeyUnknown
	}
	return table[code]
}
