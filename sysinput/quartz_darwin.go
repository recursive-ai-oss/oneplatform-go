//go:build darwin && !ios && (amd64 || arm64)

package sysinput

import (
	"context"
	"encoding/binary"
	"fmt"
	"recursiveai.org/go/oneplatform/event"
	"runtime"
	"unicode/utf16"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/keys"
)

// Quartz event types and fields (CGEventTypes.h).
const (
	leftDown      = 1
	leftUp        = 2
	rightDown     = 3
	rightUp       = 4
	mouseMoved    = 5
	leftDragged   = 6
	rightDragged  = 7
	otherDown     = 25
	otherUp       = 26
	otherDragged  = 27
	hidEventTap   = 0
	scrollByLines = 1
)

// quartz posts events at the HID tap (CGEventPost), where the system treats
// them as a device's. It needs the Accessibility permission.
type quartz struct {
	held [event.ButtonForward + 1]bool
	mods keys.Modifiers
}

func openQuartz(context.Context, config) (backend, error) {
	if err := ns.LoadFramework("ApplicationServices"); err != nil {
		return nil, unavailableX("the ApplicationServices framework")
	}
	if ns.Func("AXIsProcessTrusted", nil)&0xff == 0 {
		return nil, &PermissionError{Permission: "Accessibility",
			Detail: "allow the program in System Settings, Privacy & Security, Accessibility"}
	}
	return &quartz{}, nil
}

func (*quartz) name() Backend { return Quartz }
func (*quartz) close() error  { return nil }

// post sends an event and releases it.
func (q *quartz) post(event uintptr) error {
	if event == 0 {
		return unavailableX("an event the system accepts")
	}
	var flags uintptr
	// CGEventFlags share their values with NSEventModifierFlags.
	for mod, bit := range map[keys.Modifiers]uintptr{keys.Shift: 1 << 17, keys.Control: 1 << 18, keys.Alt: 1 << 19, keys.Meta: 1 << 20} {
		if q.mods&mod != 0 {
			flags |= bit
		}
	}
	ns.Func("CGEventSetFlags", []uintptr{event, flags})
	ns.Func("CGEventPost", []uintptr{hidEventTap, event})
	ns.CFRelease(event)
	return nil
}

func position() (x, y float64) {
	e := ns.Func("CGEventCreate", []uintptr{0})
	p := ns.Floats("CGEventGetLocation", []uintptr{e})
	ns.CFRelease(e)
	return p[0], p[1]
}

// mouse posts a pointer event at a point, which travels in the floating-point
// registers.
func (q *quartz) mouse(kind, button uintptr, x, y float64) error {
	return q.post(ns.Func("CGEventCreateMouseEvent", []uintptr{0, kind, button}, x, y))
}

func (q *quartz) move(x, y float64) error {
	switch {
	case q.held[event.ButtonLeft]:
		return q.mouse(leftDragged, 0, x, y)
	case q.held[event.ButtonRight]:
		return q.mouse(rightDragged, 1, x, y)
	case q.held[event.ButtonMiddle]:
		return q.mouse(otherDragged, 2, x, y)
	}
	return q.mouse(mouseMoved, 0, x, y)
}

func (q *quartz) moveTo(_ context.Context, x, y int) error { return q.move(float64(x), float64(y)) }

func (q *quartz) moveBy(_ context.Context, dx, dy int) error {
	x, y := position()
	return q.move(x+float64(dx), y+float64(dy))
}

func (q *quartz) button(_ context.Context, b event.Button, down bool) error {
	// CGMouseButton: left, right, center, then the thumb buttons.
	number := [...]uintptr{event.ButtonLeft: 0, event.ButtonRight: 1, event.ButtonMiddle: 2, event.ButtonBack: 3, event.ButtonForward: 4}[b]
	kind := uintptr(otherUp)
	switch {
	case b == event.ButtonLeft && down:
		kind = leftDown
	case b == event.ButtonLeft:
		kind = leftUp
	case b == event.ButtonRight && down:
		kind = rightDown
	case b == event.ButtonRight:
		kind = rightUp
	case down:
		kind = otherDown
	}
	q.held[b] = down
	x, y := position()
	return q.mouse(kind, number, x, y)
}

func (q *quartz) scroll(_ context.Context, dx, dy int) error {
	// Positive wheel values move away from the user and to the left.
	return q.post(ns.Func("CGEventCreateScrollWheelEvent2", []uintptr{0, scrollByLines, 2, uintptr(int32(-dy)), uintptr(int32(-dx)), 0}))
}

func (q *quartz) keyCode(code int, down bool) error {
	var d uintptr
	if down {
		d = 1
	}
	return q.post(ns.Func("CGEventCreateKeyboardEvent", []uintptr{0, uintptr(code), d}))
}

func (q *quartz) key(_ context.Context, k keys.Key, down bool) error {
	code := k.MacVK()
	if code < 0 {
		return fmt.Errorf("%w: key %v has no code on this system", ErrInvalid, k)
	}
	if m := k.Modifier(); down {
		q.mods |= m
	} else {
		q.mods &^= m
	}
	return q.keyCode(code, down)
}

func (q *quartz) typeText(ctx context.Context, text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	held := q.mods
	q.mods = 0 // text is not a shortcut
	defer func() { q.mods = held }()
	for _, r := range text {
		if err := ctx.Err(); err != nil {
			return err
		}
		var units []byte
		for _, u := range utf16.Encode([]rune{r}) {
			units = binary.LittleEndian.AppendUint16(units, u)
		}
		for _, down := range []uintptr{1, 0} {
			switch r {
			case '\n', '\r':
				if err := q.keyCode(keys.KeyEnter.MacVK(), down == 1); err != nil {
					return err
				}
			case '\t':
				if err := q.keyCode(keys.KeyTab.MacVK(), down == 1); err != nil {
					return err
				}
			default:
				e := ns.Func("CGEventCreateKeyboardEvent", []uintptr{0, 0, down})
				if e != 0 {
					ns.Buffer(units, func(p uintptr) {
						ns.Func("CGEventKeyboardSetUnicodeString", []uintptr{e, uintptr(len(units) / 2), p})
					})
				}
				if err := q.post(e); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
