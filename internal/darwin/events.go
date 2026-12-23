//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"math"
	"slices"
	"sync"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

var (
	classOnce sync.Once
	classErr  error
)

// Objective-C type encodings of the structures in method signatures.
const (
	encRange = "{_NSRange=QQ}"
	encPoint = "{CGPoint=dd}"
	encRect  = "{CGRect={CGPoint=dd}{CGSize=dd}}"
)

// on wraps a handler of an object that belongs to a window.
func on(fn func(*win, *ns.Call)) func(*ns.Call) {
	return func(c *ns.Call) {
		if w := owners[c.Self]; w != nil && !w.closed {
			fn(w, c)
		}
	}
}

// notify handles a delegate notification by reporting what changed.
func notify(sel string, fn func(*win)) ns.Method {
	return ns.Method{Sel: sel, Types: "v@:@", Do: on(func(w *win, _ *ns.Call) {
		if fn != nil {
			fn(w)
		}
		// A window being built reports nothing until its creation is done.
		if w.scale != 0 && w.w != 0 {
			w.sync()
		}
	})}
}

func yes(sel, types string) ns.Method {
	return ns.Method{Sel: sel, Types: types, Do: func(c *ns.Call) { c.ReturnBool(true) }}
}

// defineClasses registers the classes AppKit calls us through.
func defineClasses() error {
	classOnce.Do(func() {
		define := func(name, super string, protocols []string, ms []ns.Method) {
			if classErr == nil {
				_, classErr = ns.NewClass(name, super, protocols, ms)
			}
		}
		keyable := func(c *ns.Call) {
			w := owners[c.Self]
			c.ReturnBool(w != nil && !w.popup && (w.spec.Overlay == nil || w.spec.Overlay.Keyboard != 0))
		}
		define("OnePlatformWindow", "NSWindow", nil, []ns.Method{
			{Sel: "canBecomeKeyWindow", Types: "B@:", Do: keyable},
			{Sel: "canBecomeMainWindow", Types: "B@:", Do: keyable},
		})
		define(viewClass, "NSView", []string{"NSTextInputClient"},
			slices.Concat(inputMethods(), gestureMethods(), textMethods(), accessibilityViewMethods(), dragMethods()))
		define(elementClass, "NSAccessibilityElement", nil, elementMethods())
		define(pressClass, elementClass, nil, pressMethods())
		define(adjustClass, elementClass, nil, adjustMethods())
		define(bothClass, pressClass, nil, adjustMethods())
		define(flusherClass, "NSObject", nil, flusherMethods())
		define("OnePlatformWindowDelegate", "NSObject", []string{"NSWindowDelegate"}, []ns.Method{
			{Sel: "windowShouldClose:", Types: "B@:@", Do: on(func(w *win, c *ns.Call) {
				// The program decides; it closes the window itself.
				w.b.emit(event.CloseRequested{Target: w.target()})
			})},
			{Sel: "windowWillUseStandardFrame:defaultFrame:", Types: encRect + "@:@" + encRect, Do: on(func(w *win, c *ns.Call) {
				// Zooming fills the visible part of the screen.
				c.ReturnRect(ns.GetRect(ns.Send(w.win, "screen"), "visibleFrame"))
			})},
			{Sel: "windowDidResize:", Types: "v@:@", Do: on(func(w *win, _ *ns.Call) { w.resized() })},
			notify("windowDidMove:", nil),
			notify("windowDidMiniaturize:", nil),
			notify("windowDidDeminiaturize:", nil),
			notify("windowDidChangeBackingProperties:", nil),
			notify("windowWillEnterFullScreen:", func(w *win) { w.fsBusy = true }),
			notify("windowWillExitFullScreen:", func(w *win) { w.fsBusy = true }),
			notify("windowDidEnterFullScreen:", func(w *win) { w.fullscreenDone(false) }),
			notify("windowDidExitFullScreen:", func(w *win) { w.fullscreenDone(false) }),
			notify("windowDidFailToEnterFullScreen:", func(w *win) { w.fullscreenDone(true) }),
			notify("windowDidFailToExitFullScreen:", func(w *win) { w.fullscreenDone(true) }),
			notify("windowDidBecomeKey:", (*win).focusGained),
			notify("windowDidResignKey:", (*win).focusLost),
		})
		define("OnePlatformAppDelegate", "NSObject", []string{"NSApplicationDelegate"}, []ns.Method{
			// NSWorkspaceWillPowerOffNotification: logging out or shutting down.
			{Sel: "workspaceWillPowerOff:", Types: "v@:@", Do: func(*ns.Call) {
				if active != nil && !active.closed.Load() {
					active.emit(event.Lifecycle{State: event.SessionEnding})
				}
			}},
			{Sel: "applicationShouldTerminate:", Types: "Q@:@", Do: func(c *ns.Call) {
				if active != nil {
					active.emit(event.QuitRequested{})
				}
				c.Return(0) // NSTerminateCancel: the program decides
			}},
			{Sel: "applicationShouldHandleReopen:hasVisibleWindows:", Types: "B@:@B", Do: func(c *ns.Call) {
				if active != nil && !active.closed.Load() {
					active.emit(event.AppReopened{Visible: c.Int(1)&0xff != 0})
				}
				c.ReturnBool(true) // AppKit goes on to restore a minimized window
			}},
			{Sel: "application:openURLs:", Types: "v@:@@", Do: func(c *ns.Call) { openURLs(c.Int(1)) }},
			// NSApplicationDidChangeScreenParametersNotification.
			{Sel: "applicationDidChangeScreenParameters:", Types: "v@:@", Do: func(c *ns.Call) {
				if active != nil && !active.closed.Load() {
					active.checkDisplays()
				}
			}},
			{Sel: "applicationShouldTerminateAfterLastWindowClosed:", Types: "B@:@", Do: func(c *ns.Call) {}},
		})
	})
	return classErr
}

func (w *win) focusGained() {
	if w.focused {
		return
	}
	w.focused = true
	w.showMenus()
	w.lock()
	w.b.emit(event.Focus{Target: w.target(), Focused: true})
}

func (w *win) focusLost() {
	if !w.focused {
		return
	}
	w.focused = false
	w.unlock()
	// Keys released elsewhere are never reported here.
	for k := range keys.All() {
		if w.b.keyst.Down(k) {
			w.b.keyst.Key(k, false)
			w.b.emit(event.Key{Target: w.target(), Key: k, Down: false})
		}
	}
	w.b.emit(event.Focus{Target: w.target(), Focused: false})
}

func eventFlags(ev ns.ID) uint { return uint(ns.Send(ev, "modifierFlags")) }

// Device-dependent modifier bits (IOKit/hidsystem/IOLLEvent.h) that tell the
// left key from the right one, with the NSEventModifierFlags bit they share.
var modifierBits = map[keys.Key]struct{ side, both, generic uint }{
	keys.KeyLeftControl:  {0x0001, 0x2001, 1 << 18},
	keys.KeyRightControl: {0x2000, 0x2001, 1 << 18},
	keys.KeyLeftShift:    {0x0002, 0x0006, 1 << 17},
	keys.KeyRightShift:   {0x0004, 0x0006, 1 << 17},
	keys.KeyLeftMeta:     {0x0008, 0x0018, 1 << 20},
	keys.KeyRightMeta:    {0x0010, 0x0018, 1 << 20},
	keys.KeyLeftAlt:      {0x0020, 0x0060, 1 << 19},
	keys.KeyRightAlt:     {0x0040, 0x0060, 1 << 19},
}

// modifierDown reports whether a flagsChanged event is a press of k. Events
// posted by other programs may carry only the generic bit.
func modifierDown(k keys.Key, flags uint) bool {
	b, ok := modifierBits[k]
	if !ok {
		return false
	}
	return flags&b.side != 0 || flags&b.both == 0 && flags&b.generic != 0
}

func (w *win) keyEvent(k keys.Key, down, repeat bool, flags uint) {
	if k == keys.KeyUnknown {
		return
	}
	e := w.b.keyst.Key(k, down)
	w.b.emit(event.Key{Target: w.target(), Key: k, Modifiers: keys.ModifiersFromMac(flags), Down: down,
		Repeat: down && (repeat || e.Repeat)})
}

func keyOf(ev ns.ID) keys.Key { return keys.FromMacVK(int(ns.Send(ev, "keyCode") & 0xffff)) }

func (w *win) flagsChanged(ev ns.ID) {
	k, flags := keyOf(ev), eventFlags(ev)
	switch {
	case k == keys.KeyCapsLock:
		// Caps Lock is reported once per toggle.
		w.keyEvent(k, true, false, flags)
		w.keyEvent(k, false, false, flags)
	case k != keys.KeyUnknown:
		if _, ok := modifierBits[k]; !ok {
			return
		}
		if down := modifierDown(k, flags); down != w.b.keyst.Down(k) {
			w.keyEvent(k, down, false, flags)
		}
	}
}

// point is the event's position in the content area, top left origin.
func (w *win) point(ev ns.ID) (x, y float32) {
	p := ns.PointPoint(w.view, "convertPoint:fromView:", ns.GetPoint(ev, "locationInWindow"), 0)
	return float32(p.X), float32(ns.GetRect(w.view, "bounds").H - p.Y)
}

func (w *win) moved(ev ns.ID) {
	if w.resizeEdge != 0 {
		w.dragResize()
		return
	}
	mods := keys.ModifiersFromMac(eventFlags(ev))
	if w.locked {
		dx, dy := float32(ns.Float(ev, "deltaX")), float32(ns.Float(ev, "deltaY"))
		if dx != 0 || dy != 0 {
			w.b.emit(event.RelativeMotion{Target: w.target(), DX: dx, DY: dy})
		}
		return
	}
	x, y := w.point(ev)
	var dx, dy float32
	if w.haveLast {
		dx, dy = x-w.lastX, y-w.lastY
	}
	w.lastX, w.lastY, w.haveLast = x, y, true
	w.applyCursor()
	w.b.emit(event.PointerMove{Target: w.target(), X: x, Y: y, DX: dx, DY: dy, Modifiers: mods})
}

// button reports a press or release; n is the NSEvent buttonNumber.
func (w *win) button(ev ns.ID, down bool) {
	var b event.Button
	switch ns.Send(ev, "buttonNumber") {
	case 0:
		b = event.ButtonLeft
	case 1:
		b = event.ButtonRight
	case 2:
		b = event.ButtonMiddle
	case 3:
		b = event.ButtonBack
	case 4:
		b = event.ButtonForward
	default:
		return
	}
	if b == event.ButtonLeft {
		ns.Release(w.lastDown)
		w.lastDown = 0
		if down {
			w.lastDown = ns.Retain(ev)
		} else {
			w.resizeEdge = 0
		}
	}
	x, y := w.point(ev)
	w.b.emit(event.PointerButton{Target: w.target(), Button: b, Down: down, X: x, Y: y,
		Modifiers: keys.ModifiersFromMac(eventFlags(ev))})
}

// preciseNotch is the scroll distance in points counted as one wheel notch
// for devices that report distances, such as trackpads.
const preciseNotch = 10

func (w *win) scroll(ev ns.ID) {
	dx, dy := ns.Float(ev, "scrollingDeltaX"), ns.Float(ev, "scrollingDeltaY")
	if ns.Bool(ev, "hasPreciseScrollingDeltas") {
		dx, dy = dx/preciseNotch, dy/preciseNotch
	}
	if dx == 0 && dy == 0 || math.IsNaN(dx+dy) {
		return
	}
	// AppKit's positive deltaX scrolls towards the left.
	w.b.emit(event.Scroll{Target: w.target(), DX: float32(0 - dx), DY: float32(dy),
		Modifiers: keys.ModifiersFromMac(eventFlags(ev))})
}

// inputMethods are the NSResponder and NSView methods of the content view.
func inputMethods() []ns.Method {
	ev := func(sel string, fn func(*win, ns.ID)) ns.Method {
		return ns.Method{Sel: sel, Types: "v@:@", Do: on(func(w *win, c *ns.Call) { fn(w, c.Int(0)) })}
	}
	press := func(w *win, e ns.ID) { w.button(e, true) }
	release := func(w *win, e ns.ID) { w.button(e, false) }
	ms := []ns.Method{
		yes("acceptsFirstResponder", "B@:"),
		yes("acceptsFirstMouse:", "B@:@"),
		ev("keyDown:", (*win).keyDown),
		ev("keyUp:", func(w *win, e ns.ID) {
			if k := keyOf(e); w.b.keyst.Down(k) {
				w.keyEvent(k, false, false, eventFlags(e))
			}
		}),
		ev("flagsChanged:", (*win).flagsChanged),
		ev("mouseDown:", press), ev("rightMouseDown:", press), ev("otherMouseDown:", press),
		ev("mouseUp:", release), ev("rightMouseUp:", release), ev("otherMouseUp:", release),
		ev("mouseMoved:", (*win).moved), ev("mouseDragged:", (*win).moved),
		ev("rightMouseDragged:", (*win).moved), ev("otherMouseDragged:", (*win).moved),
		ev("mouseEntered:", func(w *win, e ns.ID) {
			w.inside = true
			w.applyCursor()
			x, y := w.point(e)
			w.lastX, w.lastY, w.haveLast = x, y, true
			w.b.emit(event.PointerInside{Target: w.target(), Inside: true, X: x, Y: y})
		}),
		ev("mouseExited:", func(w *win, e ns.ID) {
			w.inside, w.haveLast = false, false
			w.showCursor()
			x, y := w.point(e)
			w.b.emit(event.PointerInside{Target: w.target(), Inside: false, X: x, Y: y})
		}),
		ev("cursorUpdate:", func(w *win, _ ns.ID) { w.applyCursor() }),
		ev("scrollWheel:", (*win).scroll),
		{Sel: "viewDidChangeBackingProperties", Types: "v@:", Do: on(func(w *win, _ *ns.Call) {
			if w.w != 0 {
				w.sync()
			}
		})},
	}
	return ms
}
