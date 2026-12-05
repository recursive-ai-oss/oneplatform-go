package keys

import "unicode/utf8"

// Apple NSEventModifierFlag bits (AppKit/NSEvent.h). The device-independent
// mask is 0xffff0000; the low 16 bits are device-dependent and ignored.
const (
	macCapsLock = 1 << 16
	macShift    = 1 << 17
	macControl  = 1 << 18
	macOption   = 1 << 19
	macCommand  = 1 << 20
)

// ModifiersFromMac converts NSEvent.modifierFlags. The numeric-pad and
// function flags are not modifiers and are ignored, as are the device bits.
func ModifiersFromMac(flags uint) Modifiers {
	var m Modifiers
	if flags&macShift != 0 {
		m |= Shift
	}
	if flags&macControl != 0 {
		m |= Control
	}
	if flags&macOption != 0 {
		m |= Alt
	}
	if flags&macCommand != 0 {
		m |= Meta
	}
	if flags&macCapsLock != 0 {
		m |= CapsLock
	}
	return m
}

// MacTypedText filters the characters AppKit reports for a key press down to
// text a field should insert. It returns "", false when the press is a
// shortcut (Control or Command held), the text is empty, or it holds a
// control character or a code point in AppKit's private-use range U+F700 to
// U+F8FF, which AppKit uses for arrow and function keys. Option keeps its
// text because it composes characters. Invalid UTF-8 is also refused.
func MacTypedText(text string, mods Modifiers) (string, bool) {
	if text == "" || mods&(Control|Meta) != 0 || !utf8.ValidString(text) {
		return "", false
	}
	for _, r := range text {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) || (r >= 0xf700 && r <= 0xf8ff) {
			return "", false
		}
	}
	return text, true
}

// android.view.KeyEvent meta-state bits.
const (
	androidShift = 0x1
	androidAlt   = 0x2
	androidCtrl  = 0x1000
	androidMeta  = 0x10000
	androidCaps  = 0x100000
	androidNum   = 0x200000
)

// ModifiersFromAndroid converts a KeyEvent.getMetaState value. The side
// specific bits are folded into the generic ones the same way Android does.
func ModifiersFromAndroid(meta int) Modifiers {
	var m Modifiers
	if meta&androidShift != 0 {
		m |= Shift
	}
	if meta&androidCtrl != 0 {
		m |= Control
	}
	if meta&androidAlt != 0 {
		m |= Alt
	}
	if meta&androidMeta != 0 {
		m |= Meta
	}
	if meta&androidCaps != 0 {
		m |= CapsLock
	}
	if meta&androidNum != 0 {
		m |= NumLock
	}
	return m
}

var androidPad = map[int]string{
	96: "South", 97: "East", 99: "West", 100: "North",
	102: "LeftShoulder", 103: "RightShoulder",
	109: "Back", 108: "Start", 110: "Guide",
	106: "LeftStick", 107: "RightStick",
	19: "DPadUp", 20: "DPadDown", 21: "DPadLeft", 22: "DPadRight",
}

// AndroidPadButton returns the gamepad button name (South, East, West, North,
// LeftShoulder, RightShoulder, Back, Start, Guide, LeftStick, RightStick,
// DPadUp, DPadDown, DPadLeft, DPadRight) an android.view.KeyEvent key code
// stands for. ok is false for codes that are not pad buttons, and for the
// analogue triggers, which [AndroidDigitalTrigger] reports.
func AndroidPadButton(code int) (name string, ok bool) {
	name, ok = androidPad[code]
	return
}

// AndroidDigitalTrigger reports whether an android.view.KeyEvent key code is
// BUTTON_L2 (104) or BUTTON_R2 (105), the triggers of pads that report them
// as digital buttons.
func AndroidDigitalTrigger(code int) bool { return code == 104 || code == 105 }

// HIDPrintable reports whether a USB HID keyboard-page usage types a
// character: letters, digits, space, punctuation and the keypad's digits and
// arithmetic keys. Enter, Escape, Backspace, Tab, navigation keys and
// modifiers are not printable.
func HIDPrintable(usage int) bool {
	switch {
	case usage >= 0x04 && usage <= 0x27: // letters, digits
	case usage >= 0x2c && usage <= 0x38: // space .. slash
	case usage >= 0x54 && usage <= 0x57: // keypad / * - +
	case usage >= 0x59 && usage <= 0x64: // keypad 1..9, 0, ., non-US backslash
	case usage == 0x67: // keypad =
	default:
		return false
	}
	return true
}
