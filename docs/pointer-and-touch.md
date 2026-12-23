# Pointer, touch and cursors

Positions are logical pixels from the top left of the window's content.

```go
package app

import (
	"math"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

// Canvas draws with the pointer, scrolls with the wheel and zooms with a
// pinch.
type Canvas struct {
	Points           [][2]float32
	ScrollX, ScrollY float32
	Zoom             float32 // start at 1
	pinchStart       float32
	down             bool
	pressedAt        time.Duration
}

func (c *Canvas) Handle(win *oneplatform.Window, ev event.Event) {
	switch e := ev.(type) {
	case event.PointerButton:
		if e.Button != event.ButtonLeft {
			return
		}
		c.down = e.Down
		if e.Down {
			c.pressedAt = e.At
		} else if e.At-c.pressedAt >= oneplatform.LongPressTimeout() {
			c.Points = nil // a long press clears
		}
	case event.PointerMove:
		win.SetCursor(oneplatform.CursorCrosshair)
		if c.down {
			c.Points = append(c.Points, [2]float32{e.X, e.Y})
		}
	case event.Scroll: // in wheel notches
		c.ScrollX += 40 * e.DX
		c.ScrollY -= 40 * e.DY
	case event.Pinch:
		if e.Phase == event.GestureBegin {
			c.pinchStart = c.Zoom
		}
		c.Zoom = float32(math.Max(0.1, float64(c.pinchStart*e.Scale)))
	}
}
```

## Cursors

`Window.SetCursor` takes one of the CSS `cursor` keywords (`ParseCursor("col-resize")`). Setting the same shape again costs nothing. `SetCursorHidden` hides the pointer. For camera-style control, `SetCursorLocked(true)` holds it in place and delivers `event.RelativeMotion`; check `CanLockCursor` first. A browser allows it only after a user gesture.

## Touch

`event.Touch` reports each contact with an ID, a phase and, where the device has it, pressure. By default the first contact also drives the pointer and left button, so an app written for a mouse works; turn that off with `WithTouchEmulation(false)`.

## Touchpad gestures

`Window.TouchpadGestures` says which of these a window can receive.

| System | Events |
|---|---|
| macOS | `Pinch` (with rotation), `Swipe`, `SmartMagnify` |
| Wayland | `Pinch`, `Swipe`, `Hold`, where the compositor has `pointer-gestures` |
| X11 | `Pinch`, `Swipe`, with XInput 2.4 |
| Windows, browser | none |
