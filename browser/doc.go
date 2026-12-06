// Package browser holds what only a web page has, for programs built with
// GOOS=js GOARCH=wasm: the page's gamepad and canvas controls, animation
// frames, WebSockets, a persistent file area in IndexedDB and a development
// control channel. The window itself, its input and its clipboard are in
// package oneplatform and work the same as on a desktop.
//
// A page hosts one program. It supplies a canvas (id "oneplatform-canvas", or
// the name given to oneplatform.WithDisplayName) and the Go runtime's
// wasm_exec.js; no other script is needed. Two optional hooks are read from the
// page when they exist:
//
//   - globalThis.oneplatform.gamepads, a function returning a list shaped like
//     navigator.getGamepads(), replaces the browser's own list (for tests and
//     polyfills).
//   - globalThis.oneplatformControl(message) is installed by this package; it
//     returns a promise of the handler's answer, see [SetControlHandler].
//
// Everything in this package except the constants and error values exists on
// js/wasm only.
package browser

import "errors"

// MaxClipboardText is the longest text the browser clipboard moves, in
// bytes. oneplatform.Clipboard.SetText reports false for more.
const MaxClipboardText = 4 << 20

// ErrNotOpen means a WebSocket is not open: it is still connecting, closing or
// closed.
var ErrNotOpen = errors.New("browser: web socket is not open")

// ErrTooLarge means a value is larger than the area holds.
var ErrTooLarge = errors.New("browser: value too large")

// ErrBadKey means a file key is empty or longer than [MaxKeyBytes].
var ErrBadKey = errors.New("browser: invalid file key")

// MaxKeyBytes is the longest file key.
const MaxKeyBytes = 1024

// MaxFileBytes is the largest single file the area accepts.
const MaxFileBytes = 256 << 20

// MaxAreaBytes is the most the file area holds in memory in all.
const MaxAreaBytes = 1 << 30
