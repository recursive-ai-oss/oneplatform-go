//go:build darwin && !ios && (amd64 || arm64)

// Package darwin is the macOS backend: AppKit windows, input, input methods,
// the pasteboard and pixel presentation, called through package
// internal/ffi/darwin.
//
// Threading. AppKit belongs to the process's first thread. The package locks
// the main goroutine to it at start-up, so a program must create and use its
// App on the main goroutine. Only Wake may be called from another one.
// Delegate and view methods queue events; [Backend.Pump] delivers them to the
// sink, so no program code runs inside an AppKit callback, with two
// exceptions: an accessibility provider, which AppKit asks for its answers, and
// event delivery during a live resize, when Pump cannot return.
package darwin

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
)

func init() {
	// The main goroutine starts on the first thread; keep it there.
	runtime.LockOSThread()
	backend.Register(backend.Cocoa, newBackend)
}

// maxQueuedEvents bounds events waiting for Pump; pointer motion is dropped
// first when a program stops pumping.
const maxQueuedEvents = 1 << 16

// NSEvent types (NSEvent.h).
const (
	eventKeyUp              = 11
	eventApplicationDefined = 15
)

// wakeSubtype marks the application-defined event Wake posts.
const wakeSubtype = 0x4f50

type be struct {
	cfg  backend.Config
	app  ns.ID
	mode ns.ID // NSDefaultRunLoopMode
	woke atomic.Bool
	// sawWake says the pump in progress has taken a wake off the queue.
	sawWake bool
	closed  atomic.Bool

	evs      []event.Event
	menus    []*contextMenu // waiting for Pump
	tracking *contextMenu
	wins     []*win
	keyst    keys.State
	seen     backend.DisplayWatch
	// delivering is set while events are delivered from inside a live resize.
	delivering bool
	menuTurn   func() // keeps the program going while a menu is tracked
	// waiting is set while Pump blocks for the next AppKit event.
	waiting bool
}

// The backend that owns the process's windows, and the objects AppKit calls
// back with. Main thread only.
var (
	active *be
	owners = map[ns.ID]*win{} // window, view and delegate objects
	appDel ns.ID
	wake   ns.ID // the event Wake posts, built once
)

func newBackend(cfg backend.Config) (backend.Backend, error) {
	if err := ns.Load(); err != nil {
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	if !ns.IsMainThread() {
		return nil, fmt.Errorf("%w: the macOS backend must be created on the main goroutine", backend.ErrNoDisplay)
	}
	if err := defineClasses(); err != nil {
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	b := &be{cfg: cfg}
	var err error
	ns.Pool(func() { err = b.start() })
	if err != nil {
		return nil, err
	}
	b.seen.Changed(b.Displays()) // what later news is compared with
	active = b
	return b, nil
}

func (b *be) start() error {
	b.app = ns.Send(ns.Class("NSApplication"), "sharedApplication")
	if b.app == 0 || ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "count") == 0 {
		return fmt.Errorf("%w: no window server session", backend.ErrNoDisplay)
	}
	// NSApplicationActivationPolicyRegular or Accessory (no Dock icon).
	policy := uintptr(0)
	if b.cfg.Accessory {
		policy = 1
	}
	ns.Send(b.app, "setActivationPolicy:", policy)
	macmenu.EnsureMain()
	if appDel == 0 {
		appDel = ns.New("OnePlatformAppDelegate")
		ns.Send(b.app, "setDelegate:", appDel)
		center := ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter")
		ns.Send(center, "addObserver:selector:name:object:", appDel, ns.Sel("workspaceWillPowerOff:"),
			ns.Constant("NSWorkspaceWillPowerOffNotification"), 0)
		ns.Send(b.app, "finishLaunching")
	}
	b.mode = ns.Constant("NSDefaultRunLoopMode")
	if !makeWake() {
		return fmt.Errorf("%w: cannot create the wake event", backend.ErrNoDisplay)
	}
	return nil
}

// makeWake creates the event that wakes a waiting run loop, once.
func makeWake() bool {
	if wake == 0 {
		// +otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:
		wake = ns.Retain(ns.SendF(ns.Class("NSEvent"), "otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
			[]uintptr{eventApplicationDefined, 0, 0, 0, wakeSubtype, 0, 0}, 0, 0, 0))
	}
	return wake != 0
}

// SetMenuLoopHandler sets what runs while a popup menu is tracked.
func (b *be) SetMenuLoopHandler(fn func()) { b.menuTurn = fn }

// every performs fn on the main thread at intervals until stop is called, in
// the run loop modes of menus and modal panels too.
func every(interval time.Duration, fn func()) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			_ = OnMain(ctx, func() {
				if ctx.Err() == nil {
					fn()
				}
			})
		}
	}()
	return cancel
}

// KeepModalAwake wakes a modal loop at intervals until stop is called. A button
// of a modal panel pressed through accessibility stops the loop without an
// event, and the loop only looks after one (NSApplication, stopModal). Call it
// before the loop is entered; the wakes are performed by the loop itself.
func KeepModalAwake() (stop func()) {
	return every(100*time.Millisecond, func() {
		if makeWake() {
			ns.Send(ns.Send(ns.Class("NSApplication"), "sharedApplication"), "postEvent:atStart:", wake, 0)
		}
	})
}

// StopModal ends the running modal loop with NSModalResponseAbort. Call it on
// the main thread, only while such a loop runs.
func StopModal() {
	app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
	ns.Send(app, "stopModalWithCode:", ^uintptr(1000)) // -1001
	// The loop looks at the code after its next event.
	if makeWake() {
		ns.Send(app, "postEvent:atStart:", wake, 1)
	}
}

func (b *be) Kind() backend.Kind { return backend.Cocoa }

// emit queues an event for Pump.
func (b *be) emit(e event.Event) {
	if len(b.evs) >= maxQueuedEvents {
		kept := b.evs[:0]
		for _, o := range b.evs {
			if _, ok := o.(event.PointerMove); !ok {
				kept = append(kept, o)
			}
		}
		b.evs = kept
		if len(b.evs) >= maxQueuedEvents {
			b.evs = b.evs[1:]
		}
	}
	b.evs = append(b.evs, e)
	// A delegate method can run while Pump waits for an AppKit event, as for a
	// close pressed through accessibility. No event follows by itself, so the
	// wait is ended.
	if b.waiting && ns.IsMainThread() {
		b.Wake()
	}
}

func (b *be) drain() int {
	evs := b.evs
	b.evs = nil
	for _, e := range evs {
		if b.cfg.Sink != nil {
			b.cfg.Sink(e)
		}
	}
	return len(evs)
}

// Pump dispatches AppKit events, waiting up to timeout for the first that
// produces an event of ours, and delivers ours to the sink.
func (b *be) Pump(ctx context.Context, timeout time.Duration) error {
	if b.delivering {
		return ctx.Err() // AppKit's resize loop is already dispatching
	}
	if b.closed.Load() {
		b.drain()
		return backend.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, b.Wake)
	defer stop()
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	if len(b.menus) > 0 {
		b.trackMenus()
	}
	poll := timeout < 0 || len(b.evs) > 0
	// A Wake ends a wait. A poll takes its event off AppKit's queue too, so it
	// puts the flag back for the next wait.
	b.sawWake = false
	if b.woke.Load() {
		poll = true
	}
	defer func() {
		woken := b.woke.Swap(false) || b.sawWake
		if woken && timeout < 0 {
			b.woke.Store(true)
		}
	}()
	for {
		done := false
		ns.Pool(func() {
			var until ns.ID
			switch {
			case poll:
				until = ns.Send(ns.Class("NSDate"), "distantPast")
			default:
				wait := time.Duration(-1)
				if timeout > 0 {
					wait = max(time.Until(deadline), 0)
				}
				if b.watching() && (wait < 0 || wait > 16*time.Millisecond) {
					wait = 16 * time.Millisecond
				}
				if wait < 0 {
					until = ns.Send(ns.Class("NSDate"), "distantFuture")
				} else {
					until = ns.SendF(ns.Class("NSDate"), "dateWithTimeIntervalSinceNow:", nil, wait.Seconds())
				}
			}
			// NSEventMaskAny is NSUIntegerMax.
			b.waiting = !poll && len(b.evs) == 0
			ev := ns.Send(b.app, "nextEventMatchingMask:untilDate:inMode:dequeue:", ^uintptr(0), until, b.mode, 1)
			b.waiting = false
			if ev != 0 {
				if b.dispatch(ev) {
					poll = true
				}
			} else if poll || (timeout > 0 && !time.Now().Before(deadline)) {
				done = true
			}
			b.watch()
		})
		// Past the deadline, take only what is already queued.
		if timeout > 0 && !time.Now().Before(deadline) {
			poll = true
		}
		if done {
			break
		}
		if len(b.evs) > 0 {
			poll = true // take what is already there, then return
		}
		if len(b.wins) == 0 && b.closed.Load() {
			break
		}
	}
	ns.Pool(func() {
		for _, w := range b.wins {
			w.sync()
		}
	})
	b.drain()
	return ctx.Err()
}

// dispatch handles one AppKit event and reports whether it was a wake-up.
func (b *be) dispatch(ev ns.ID) bool {
	switch ns.Send(ev, "type") {
	case eventApplicationDefined:
		if ns.Send(ev, "subtype")&0xffff == wakeSubtype {
			woken := b.woke.Swap(false)
			b.sawWake = b.sawWake || woken
			return woken
		}
	case eventKeyUp:
		// NSApplication does not forward a key-up while Command is held.
		if keys.ModifiersFromMac(uint(ns.Send(ev, "modifierFlags")))&keys.Meta != 0 {
			if kw := ns.Send(b.app, "keyWindow"); kw != 0 {
				ns.Send(kw, "sendEvent:", ev)
				return false
			}
		}
	}
	ns.Send(b.app, "sendEvent:", ev)
	return false
}

// Displays returns every screen, the primary first, in desktop points.
func (b *be) Displays() []backend.Display {
	var out []backend.Display
	ns.Pool(func() {
		list, h := screens()
		for i, s := range list {
			name, _ := ns.GoString(ns.Send(s, "localizedName"), 1024)
			if name == "" {
				// The number the capture package gives such a screen: its
				// display ID.
				if n := ns.Send(ns.Send(s, "deviceDescription"), "objectForKey:", ns.String("NSScreenNumber")); n != 0 {
					name = "Display " + strconv.FormatUint(uint64(uint32(ns.Send(n, "unsignedIntValue"))), 10)
				}
			}
			scale := ns.Float(s, "backingScaleFactor")
			if scale <= 0 {
				scale = 1
			}
			out = append(out, backend.Display{Name: name, Bounds: toDesktop(ns.GetRect(s, "frame"), h),
				WorkArea: toDesktop(ns.GetRect(s, "visibleFrame"), h), Scale: float32(scale), Primary: i == 0})
		}
	})
	backend.NameDisplays(out)
	return out
}

// checkDisplays reports a change of the screens once, however often AppKit
// says their parameters changed.
func (b *be) checkDisplays() {
	if b.seen.Changed(b.Displays()) {
		b.emit(event.DisplaysChanged{})
	}
}

// Wake makes a Pump in progress, or the next one, return. It is safe from any
// goroutine.
func (b *be) Wake() {
	if b.woke.Swap(true) || b.closed.Load() {
		return
	}
	// -postEvent:atStart: may be sent from any thread.
	ns.Pool(func() { ns.Send(b.app, "postEvent:atStart:", wake, 0) })
}

// screens returns each NSScreen with the height of the primary one, the
// origin from which desktop coordinates are flipped.
func screens() (list []ns.ID, primaryHeight float64) {
	a := ns.Send(ns.Class("NSScreen"), "screens")
	n := min(ns.Send(a, "count"), 64)
	for i := uintptr(0); i < n; i++ {
		list = append(list, ns.Send(a, "objectAtIndex:", i))
	}
	if len(list) > 0 {
		primaryHeight = ns.GetRect(list[0], "frame").H
	}
	return list, primaryHeight
}

// toDesktop converts an AppKit rectangle (points, origin at the bottom left of
// the primary screen) to desktop coordinates with the origin at its top left.
func toDesktop(r ns.Rect, primaryHeight float64) placement.Rect {
	return placement.Rect{X: round(r.X), Y: round(primaryHeight - r.Y - r.H), Width: round(r.W), Height: round(r.H)}
}

// WorkAreas returns every screen's visible frame in desktop points, the
// primary first.
func (b *be) WorkAreas() []placement.Rect {
	var out []placement.Rect
	ns.Pool(func() {
		list, h := screens()
		for _, s := range list {
			out = append(out, toDesktop(ns.GetRect(s, "visibleFrame"), h))
		}
	})
	return out
}

// Clipboard returns the general pasteboard.
func (b *be) Clipboard() backend.Clipboard { return pasteboard{} }

// Close closes every window. The shared NSApplication lives as long as the
// process, so another App may be created afterwards.
func (b *be) Close() error {
	if !ns.IsMainThread() || b.closed.Swap(true) {
		return nil
	}
	ns.Pool(func() {
		for len(b.wins) > 0 {
			b.wins[len(b.wins)-1].destroy()
		}
		// Let the window server take the windows off the screen.
		b.flush()
	})
	b.drain()
	if active == b {
		active = nil
	}
	return nil
}

// flush dispatches the events already queued and commits pending drawing.
func (b *be) flush() {
	past := ns.Send(ns.Class("NSDate"), "distantPast")
	for i := 0; i < 256; i++ {
		ev := ns.Send(b.app, "nextEventMatchingMask:untilDate:inMode:dequeue:", ^uintptr(0), past, b.mode, 1)
		if ev == 0 {
			break
		}
		b.dispatch(ev)
	}
	ns.Send(ns.Class("CATransaction"), "flush")
}

// watching reports whether a popup needs the global mouse buttons polled.
func (b *be) watching() bool {
	for _, w := range b.wins {
		if w.grab {
			return true
		}
	}
	return false
}

// watch dismisses grabbing popups on a press outside the program's windows.
// AppKit has no pointer grab, and a press elsewhere goes to another program.
func (b *be) watch() {
	if !b.watching() {
		return
	}
	pressed := ns.Send(ns.Class("NSEvent"), "pressedMouseButtons") != 0
	var fresh bool
	for _, w := range b.wins {
		if w.grab {
			fresh = fresh || (pressed && !w.wasPressed)
			w.wasPressed = pressed
		}
	}
	if !fresh {
		return
	}
	p := ns.GetPoint(ns.Class("NSEvent"), "mouseLocation")
	for _, w := range b.wins {
		r := ns.GetRect(w.win, "frame")
		if p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H {
			return
		}
	}
	b.dismissPopups()
}

// dismissPopups closes every grabbing popup, the newest first.
func (b *be) dismissPopups() {
	for i := len(b.wins) - 1; i >= 0; i-- {
		if i < len(b.wins) && b.wins[i].grab {
			w := b.wins[i]
			b.emit(event.PopupDismissed{Target: w.target()})
			w.destroy()
		}
	}
}
