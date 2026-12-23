package oneplatform

import "recursiveai.org/go/oneplatform/placement"

// Insets are distances in logical pixels from each edge of a window: a safe
// area around a notch or system bars, or the room an on-screen keyboard takes.
type Insets struct{ Left, Top, Right, Bottom int }

// CombineInsets merges a safe area with an on-screen keyboard of the given
// height: the bottom inset is the larger of the two. A negative height counts
// as none.
func CombineInsets(safe Insets, keyboardHeight int) Insets {
	safe.Bottom = max(safe.Bottom, keyboardHeight, 0)
	return safe
}

// RemainingArea returns the part of a width by height window the insets leave,
// never with a negative size.
// It is a layout helper, mostly for phones.
func RemainingArea(width, height int, in Insets) placement.Rect {
	return placement.Rect{X: in.Left, Y: in.Top, Width: max(width-in.Left-in.Right, 0), Height: max(height-in.Top-in.Bottom, 0)}
}

// ScrollToReveal returns how far content must scroll up so a field whose
// bottom edge is fieldBottom stays visible, with margin pixels to spare, above
// an on-screen keyboard of keyboardHeight in a window windowHeight tall. It is
// 0 when the field is already visible.
func ScrollToReveal(fieldBottom, windowHeight, keyboardHeight, margin int) int {
	return max(fieldBottom+margin-(windowHeight-max(keyboardHeight, 0)), 0)
}
