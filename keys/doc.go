// Package keys is the key, modifier and text model shared by every
// oneplatform backend.
//
// A [Key] names a physical key position by its W3C UI Events code ("KeyA",
// "Digit1", "ShiftLeft" is [KeyLeftShift]); it does not depend on the layout.
// The From functions translate the native codes of each platform into keys
// and the To functions go back where a platform has one: Linux evdev, Win32
// virtual keys and scan codes, macOS virtual key codes, USB HID usages,
// Android key codes and DOM code strings. A native code with no key maps to
// [KeyUnknown], never to an error, because unknown keys arrive in normal use.
//
// [Modifiers] is the set of modifier keys held. [State] turns a stream of
// key transitions into [Event] values with the modifiers and auto-repeat flag
// each carries, and [Text] and [Composition] build the text and input-method
// events a window delivers. Nothing here touches the operating system, so the
// package builds on every target and is safe for concurrent use only where a
// type says so.
package keys
