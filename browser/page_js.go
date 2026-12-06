//go:build js && wasm

package browser

import (
	"context"
	"syscall/js"

	"recursiveai.org/go/oneplatform"
	jsbackend "recursiveai.org/go/oneplatform/internal/js"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

// Gamepad is a pad the page reports.
type Gamepad struct {
	// Name is Gamepad.id, the browser's description of the device.
	Name string
	// Mapped is true when the browser reports the "standard" mapping; any
	// other pad is read with the standard layout assumed.
	Mapped bool
	// CanRumble is always false: the browser host does not drive motors.
	CanRumble bool
	// State is the pad on the standard layout, after dead zones.
	State gamepad.State
}

// GamepadAt returns the pad in the browser's gamepad slot (Gamepad.index);
// ok is false when the slot is empty. Slot numbers are what gamepad events
// carry as Pad.
func GamepadAt(slot int) (g Gamepad, ok bool) {
	p, ok := jsbackend.PadState(slot)
	return Gamepad(p), ok
}

// SetGamepadDeadZones sets the dead zones applied to sticks and triggers,
// each 0 up to (not including) 1; see gamepad.DeadZones. The default is none:
// the browser reports calibrated values already.
func SetGamepadDeadZones(stick, trigger float64) { jsbackend.SetDeadZones(stick, trigger) }

// PointerModifiers returns, and forgets, the modifier keys that were down for
// each mouse pointer and wheel event delivered since the last call, in
// delivery order. Events of touch contacts have no entry. It exists because
// pointer events do not carry modifiers themselves; programs normally read
// oneplatform.Input.Modifiers.
func PointerModifiers() []keys.Modifiers { return jsbackend.PointerModifiers() }

// Canvas returns the canvas element a window draws into, for a program that
// takes it over for WebGL or WebGPU. Ask for a drawing context only on a
// window opened with oneplatform.SoftwareSurface, which leaves the canvas to
// the program; Present uses a 2D context.
func Canvas(h oneplatform.Handle) (js.Value, bool) { return jsbackend.CanvasOf(h) }

// TextInputHints are the on-screen keyboard hints of a text field.
type TextInputHints struct {
	// Keyboard is 0 text, 1 email, 2 number, 3 phone, 4 url, 5 password.
	Keyboard int
	// ReturnKey is 0 default, 1 done, 2 go, 3 next, 4 search, 5 send, 6 new line.
	ReturnKey int
	// Autocorrect turns on the browser's autocorrection and spell checking.
	Autocorrect bool
}

// SetTextInputHints sets the hints the window's next text input request uses
// (inputmode, type, enterkeyhint and autocorrect of the hidden field); they
// reset when text input stops. It reports false for a handle that is not the
// page's window.
func SetTextInputHints(h oneplatform.Handle, hints TextInputHints) bool {
	return jsbackend.SetTextInputHints(h, jsbackend.Hints(hints))
}

// --- animation frames ---

var frames struct {
	fn  js.Func
	id  js.Value
	on  bool
	cb  func(float64)
	set bool
}

// StartFrames calls fn with the frame time (milliseconds, increasing) before
// every browser repaint until [StopFrames]. Frames are requested only while
// started: an idle page asks the browser for none. fn runs on its own
// goroutine and must not block. Starting again replaces fn.
func StartFrames(fn func(timeMillis float64)) {
	frames.cb = fn
	if frames.on {
		return
	}
	frames.on = true
	if !frames.set {
		frames.set = true
		frames.fn = js.FuncOf(func(_ js.Value, args []js.Value) any {
			if !frames.on {
				return nil
			}
			frames.id = js.Global().Call("requestAnimationFrame", frames.fn)
			if cb := frames.cb; cb != nil && len(args) > 0 {
				cb(args[0].Float())
			}
			return nil
		})
	}
	frames.id = js.Global().Call("requestAnimationFrame", frames.fn)
}

// StopFrames ends the frame loop. It is safe to call when none runs.
func StopFrames() {
	if !frames.on {
		return
	}
	frames.on = false
	if frames.id.Truthy() {
		js.Global().Call("cancelAnimationFrame", frames.id)
	}
}

// --- development control ---

// maxControlMessage bounds a message from the page's script.
const maxControlMessage = 16 << 20

var control struct {
	h func(context.Context, string) (string, error)
}

// SetControlHandler installs the function that answers control messages from
// the page's script, for development builds that a tool drives: the page calls
// globalThis.oneplatformControl(message) and gets a promise of the handler's
// answer. The handler runs on its own goroutine and may block; a returned
// error becomes the answer "error: <message>". With no handler (nil, the
// default) every message is answered "error: no control handler", so a release
// build that never calls this answers nothing useful.
func SetControlHandler(h func(ctx context.Context, message string) (string, error)) { control.h = h }

func init() {
	js.Global().Set("oneplatformControl", js.FuncOf(func(_ js.Value, args []js.Value) any {
		msg := ""
		if len(args) > 0 {
			msg = args[0].String()
		}
		executor := js.FuncOf(func(_ js.Value, a []js.Value) any {
			resolve := a[0]
			go func() {
				resolve.Invoke(answer(msg))
			}()
			return nil
		})
		return js.Global().Get("Promise").New(executor)
	}))
}

func answer(msg string) string {
	h := control.h
	if h == nil {
		return "error: no control handler"
	}
	if len(msg) > maxControlMessage {
		return "error: message too large"
	}
	out, err := h(context.Background(), msg)
	if err != nil {
		return "error: " + err.Error()
	}
	return out
}
