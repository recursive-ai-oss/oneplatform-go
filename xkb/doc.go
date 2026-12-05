// Package xkb reads XKB keymap text and runs the keyboard state machine that
// turns key presses into keysyms and text.
//
// [Parse] compiles the text form of a complete keymap (an xkb_keymap with
// keycodes, types, compat and symbols sections, the format compositors send
// over wl_keyboard and xkbcomp writes) into a [Keymap]. A [State] follows
// key events or a compositor's modifier masks and answers what a key types.
// The format is described by the X Keyboard Extension protocol
// specification and the xkbcommon keymap text format pages.
//
// Keymap text is untrusted input. Parse bounds its size, nesting and every
// table, never panics and reports problems as a [*ParseError] satisfying
// errors.Is(err, [ErrMalformed]). Include statements name files; this
// package reads none, so a keymap that includes anything is refused: pass a
// flattened keymap.
//
// Keycodes are XKB keycodes: the Linux evdev code plus 8. [KeyFor] converts
// one to a [keys.Key].
package xkb
