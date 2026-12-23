package oneplatform

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"iter"
	"math"
	"os"
	"runtime"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

// App is a connection to a window system: its windows, its event queue and
// the input held. Create one with [New], or let [Run] do it on a locked
// thread. An App and its windows are used from one goroutine, the app's; only
// [App.Post] and [App.Wake] may be called from others.
type App struct {
	cfg     appConfig
	be      backend.Backend
	windows []*Window
	nextID  event.WindowID
	queue   []event.Event
	head    int
	dropped int
	input   *InputState
	inj     *Injector
	clip    *Clipboard
	primary *Clipboard // the primary selection
	pads    *padSource
	quit    bool
	closed  bool

	primaryTouch int
	hasPrimary   bool
	extensions   map[string]any
	err          error

	// posted holds the functions other goroutines have handed over.
	postMu     sync.Mutex
	posted     []func()
	postClosed bool
	// creating is the ID of the window being made, and sized whether the
	// backend has said its size.
	creating    event.WindowID
	sized       bool
	stopSession func()
	look        appearanceState

	// bus is the session bus, dialled when first needed (Linux).
	bus         *dbus.Conn
	hostWatched *dbus.Conn // the connection that reports the menu host
	menuBars    int
}

// New connects to the window system chosen by the options. It does not lock
// the calling thread; use [Run] where the platform needs one.
func New(opts ...Option) (*App, error) {
	cfg := defaultConfig()
	for _, o := range opts {
		o(&cfg)
	}
	a := &App{cfg: cfg, nextID: 1, input: newInput(), extensions: map[string]any{}}
	a.inj = &Injector{app: a}
	be, err := openBackend(cfg, a.deliver)
	if err != nil {
		return nil, err
	}
	a.be = be
	if cfg.gamepads && runtime.GOOS != "js" {
		a.pads, err = openPads(a.Wake, gamepad.WithDeadZones(cfg.deadZones))
		if err != nil {
			be.Close()
			return nil, err
		}
	}
	a.clip = &Clipboard{app: a, sel: selectionClipboard}
	a.primary = &Clipboard{app: a, sel: selectionPrimary}
	a.stopSession = watchSession(a)
	if (len(cfg.schemes) > 0 || cfg.documents) && len(os.Args) > 1 {
		a.DeliverArgs(os.Args[1:])
	}
	return a, nil
}

// Run locks the calling goroutine to its operating-system thread, creates an
// App, calls main with it and closes the App when main returns. It is the
// form AppKit and Win32 need; call it from main (or from init for macOS).
func Run(main func(*App) error, opts ...Option) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, err := New(opts...)
	if err != nil {
		return err
	}
	err = main(a)
	return errors.Join(err, a.Close())
}

// Backend reports which backend the app runs on.
func (a *App) Backend() BackendKind { return BackendKind(a.be.Kind()) }

// Input returns the held-input state.
func (a *App) Input() *InputState { return a.input }

// Injector returns the app's input injector.
func (a *App) Injector() *Injector { return a.inj }

// Clipboard returns the system clipboard, the one of copy and paste.
func (a *App) Clipboard() *Clipboard { return a.clip }

// PrimarySelection returns the selection of X11 and Wayland that a middle click
// pastes. Where there is none, its methods answer [ErrUnsupported].
func (a *App) PrimarySelection() *Clipboard { return a.primary }

// Windows lists the open windows, oldest first.
func (a *App) Windows() []*Window { return append([]*Window(nil), a.windows...) }

// Window returns the open window with the ID, such as an event's, or nil.
func (a *App) Window(id event.WindowID) *Window {
	for _, w := range a.windows {
		if w.id == id {
			return w
		}
	}
	return nil
}

// Gamepads returns the manager of the system's pads, for their state, mappings
// and rumble, or nil: without [WithGamepadDevices], and on a system with no
// reader. The app drains its events, so do not receive from its Events.
func (a *App) Gamepads() *gamepad.Manager {
	if a.pads == nil {
		return nil
	}
	return a.pads.m
}

// WorkAreas returns each screen's usable area in desktop pixels.
func (a *App) WorkAreas() []placement.Rect { return a.be.WorkAreas() }

// QuitRequested reports whether a quit was requested, by the system or by
// [App.RequestQuit].
func (a *App) QuitRequested() bool { return a.quit }

// RequestQuit asks the program to quit: it sets [App.QuitRequested] and posts
// [event.QuitRequested]. Nothing is closed.
func (a *App) RequestQuit() { a.deliver(event.QuitRequested{}) }

// DroppedEvents counts events discarded because the queue was full (8192).
func (a *App) DroppedEvents() int { return a.dropped }

// Post hands f to the app's goroutine, which runs it inside [App.Poll],
// [App.Wait] or [App.Events], in the order posted. It is how work done elsewhere
// (a dialog, a tray menu, a download) reaches windows:
//
//	go func() {
//		data, err := load()
//		app.Post(func() { show(win, data, err) })
//	}()
//
// It does not wait for f and may be called from any goroutine, the app's
// included. It reports whether f was queued: false for nil and once the app is
// closed. A function still waiting when the app closes never runs.
func (a *App) Post(f func()) bool {
	if f == nil {
		return false
	}
	a.postMu.Lock()
	defer a.postMu.Unlock()
	if a.postClosed {
		return false
	}
	a.posted = append(a.posted, f)
	a.be.Wake()
	return true
}

// Wake makes a blocked [App.Wait] or [App.Events] pump return, or the next one
// that would block return at once. It may be called from any goroutine.
func (a *App) Wake() {
	a.postMu.Lock()
	defer a.postMu.Unlock()
	if !a.postClosed {
		a.be.Wake()
	}
}

// Poll queues the events the window system has ready and runs the posted
// functions, without waiting. Read the events with [App.Next].
func (a *App) Poll() error { return a.pump(context.Background(), -1) }

// Wait is [App.Poll] that first waits until something happens: window-system
// activity, [App.Post] or [App.Wake]. It returns at once when events are already
// queued, and returns ctx.Err() if ctx ends first, so a context with a timeout
// bounds the wait.
func (a *App) Wait(ctx context.Context) error { return a.pump(ctx, 0) }

// pump waits for activity (timeout 0) or not (negative).
func (a *App) pump(ctx context.Context, timeout time.Duration) error {
	if a.closed {
		return ErrClosed
	}
	if a.head < len(a.queue) || a.pads != nil && len(a.pads.out) > 0 || a.pending() > 0 {
		timeout = -1
	}
	err := a.be.Pump(ctx, timeout)
	a.drainPads()
	a.runPosted()
	return err
}

func (a *App) pending() int {
	a.postMu.Lock()
	defer a.postMu.Unlock()
	return len(a.posted)
}

// runPosted runs the functions posted so far; those they post wait for the next
// pump. One is taken at a time so that a function that pumps keeps the order.
func (a *App) runPosted() {
	for n := a.pending(); n > 0 && !a.closed; n-- {
		a.postMu.Lock()
		if len(a.posted) == 0 {
			a.postMu.Unlock()
			return
		}
		f := a.posted[0]
		a.posted[0] = nil
		a.posted = a.posted[1:]
		a.postMu.Unlock()
		f()
	}
}

// drainPads delivers the gamepad events waiting.
func (a *App) drainPads() {
	if a.pads == nil {
		return
	}
	for {
		select {
		case ev := <-a.pads.out:
			a.deliver(ev)
		default:
			return
		}
	}
}

// Next removes and returns the oldest queued event; ok is false when there is
// none.
func (a *App) Next() (ev event.Event, ok bool) {
	if a.head >= len(a.queue) {
		return nil, false
	}
	ev = a.queue[a.head]
	a.queue[a.head] = nil
	a.head++
	if a.head == len(a.queue) {
		a.queue, a.head = a.queue[:0], 0
	}
	return ev, true
}

// Events yields events as they arrive, pumping the window system as needed,
// until ctx ends, the app closes or the caller stops. A pump error ends the
// sequence; read it with [App.Err].
func (a *App) Events(ctx context.Context) iter.Seq[event.Event] {
	return func(yield func(event.Event) bool) {
		for ctx.Err() == nil && !a.closed {
			if ev, ok := a.Next(); ok {
				if !yield(ev) {
					return
				}
				continue
			}
			if err := a.Wait(ctx); err != nil {
				a.err = err
				return
			}
		}
	}
}

// Err returns the error that ended the last [App.Events] sequence, if any;
// a context ending is not an error here.
func (a *App) Err() error {
	if errors.Is(a.err, context.Canceled) || errors.Is(a.err, context.DeadlineExceeded) {
		return nil
	}
	return a.err
}

// deliver is the backend's sink and the injector's route in.
func (a *App) deliver(ev event.Event) {
	if a.closed {
		return
	}
	ev = stamp(a.withModifiers(ev))
	switch e := ev.(type) {
	case event.DragDone:
		a.dragDone(e)
		return
	case event.QuitRequested:
		a.quit = true
	case event.Focus:
		for _, w := range a.windows {
			if w.id == e.Window && w.activation != nil {
				w.activation(e.Focused)
			}
		}
	case event.ContextMenuClosed:
		if !a.menuClosed(e.Window) {
			return
		}
	case event.PopupDismissed:
		a.forget(e.Window)
	case event.Resize:
		a.sized = a.sized || e.Window == a.creating
		a.push(ev)
		for _, w := range a.windows {
			if w.id == e.Window {
				w.placeAccessibility()
				if w.onResize != nil {
					w.onResize(e)
				}
				break
			}
		}
		return
	case event.Move:
		for _, w := range a.windows {
			if w.id == e.Window {
				w.placeAccessibility()
			}
		}
	case event.Touch:
		a.touch(e)
		return
	case event.PointerButton:
		a.push(ev)
		if e.Pointer != event.PointerTouch && a.asksForMenu(e) {
			a.push(event.ContextMenuRequested{Target: e.Target, X: e.X, Y: e.Y})
		}
		return
	case event.Key:
		a.push(ev)
		if e.Down && !e.Repeat && (e.Key == keys.KeyMenu || e.Key == keys.KeyF10 && e.Modifiers&^(keys.CapsLock|keys.NumLock) == keys.Shift) {
			nan := float32(math.NaN())
			a.push(event.ContextMenuRequested{Target: e.Target, X: nan, Y: nan})
		}
		return
	}
	a.push(ev)
}

// started is the zero of the events' monotonic clock.
var started = time.Now()

func stamp(ev event.Event) event.Event {
	switch e := ev.(type) {
	case event.PointerMove:
		if e.At == 0 {
			e.At = time.Since(started)
		}
		return e
	case event.PointerButton:
		if e.At == 0 {
			e.At = time.Since(started)
		}
		return e
	case event.Touch:
		if e.At == 0 {
			e.At = time.Since(started)
		}
		return e
	}
	return ev
}

// touch posts a touch event and, when emulation is on, the pointer events of
// the first contact (touch-driven pointer moves, then the left button).
func (a *App) touch(e event.Touch) {
	if e.Phase == event.TouchDown && !a.hasPrimary {
		a.primaryTouch, a.hasPrimary = e.ID, true
	}
	primary := a.hasPrimary && e.ID == a.primaryTouch
	e.Primary = primary
	a.push(e)
	if !primary || !a.cfg.touchEmulates {
		if primary && e.Phase >= event.TouchUp {
			a.hasPrimary = false
		}
		return
	}
	mv := event.PointerMove{Target: e.Target, X: e.X, Y: e.Y, DX: e.X - a.input.px, DY: e.Y - a.input.py, Pointer: e.Pointer, Modifiers: e.Modifiers, At: e.At}
	switch e.Phase {
	case event.TouchDown:
		a.input.fromTouch = true
		a.push(mv)
		a.push(event.PointerButton{Target: e.Target, Button: event.ButtonLeft, Down: true, X: e.X, Y: e.Y, Pointer: e.Pointer, Modifiers: e.Modifiers, At: e.At})
	case event.TouchMove:
		a.push(mv)
	case event.TouchUp, event.TouchCancel:
		a.push(mv)
		a.push(event.PointerButton{Target: e.Target, Button: event.ButtonLeft, Down: false, X: e.X, Y: e.Y, Pointer: e.Pointer, Modifiers: e.Modifiers, At: e.At})
		a.hasPrimary = false
		a.input.fromTouch = false
	}
}

func (a *App) push(ev event.Event) {
	a.input.observe(ev)
	if len(a.queue)-a.head >= a.cfg.queueLimit {
		a.dropped++
		return
	}
	a.queue = append(a.queue, ev)
}

func (a *App) forget(id event.WindowID) {
	for i, w := range a.windows {
		if w.id == id {
			w.closed = true
			a.windows = append(a.windows[:i], a.windows[i+1:]...)
			return
		}
	}
}

// Close closes every window and disconnects. It is safe to call twice.
func (a *App) Close() error {
	if a.closed {
		return nil
	}
	var errs []error
	for _, w := range append([]*Window(nil), a.windows...) {
		errs = append(errs, w.Close())
	}
	a.look.stop()
	a.closeBus()
	a.stopSession()
	a.closed = true
	a.postMu.Lock()
	a.postClosed, a.posted = true, nil
	a.postMu.Unlock()
	if a.pads != nil {
		errs = append(errs, a.pads.close())
		a.pads = nil
	}
	errs = append(errs, a.be.Close())
	a.windows = nil
	return errors.Join(errs...)
}

// NewWindow opens a window.
func (a *App) NewWindow(opts ...WindowOption) (*Window, error) {
	if a.closed {
		return nil, ErrClosed
	}
	cfg := defaultWindowConfig()
	for _, o := range opts {
		o(&cfg)
	}
	spec := cfg.spec
	if cfg.over != nil {
		spec.Role = backend.Overlay
		spec.Overlay = &backend.OverlaySpec{Layer: int(cfg.over.Layer), Anchors: int(cfg.over.Anchors),
			MarginTop: cfg.over.MarginTop, MarginRight: cfg.over.MarginRight, MarginBottom: cfg.over.MarginBottom,
			MarginLeft: cfg.over.MarginLeft, ExclusiveZone: cfg.over.ExclusiveZone, Keyboard: int(cfg.over.Keyboard),
			ClickThrough: cfg.over.ClickThrough, Fallback: cfg.over.FallbackToToplevel, Namespace: cfg.over.Namespace}
	}
	return a.open(spec, cfg.parent)
}

// NewPopup opens a popup against parent; see [Popup].
func (a *App) NewPopup(parent *Window, p Popup) (*Window, error) {
	if a.closed {
		return nil, ErrClosed
	}
	if parent == nil || parent.closed {
		return nil, fmt.Errorf("oneplatform: popup parent: %w", ErrClosed)
	}
	if p.Width <= 0 || p.Height <= 0 {
		return nil, errors.New("oneplatform: popup size must be positive")
	}
	if p.Anchor == placement.None {
		p.Anchor = placement.BottomLeft
	}
	if p.Gravity == placement.None {
		p.Gravity = placement.BottomRight
	}
	spec := backend.WindowSpec{Role: backend.Popup, Width: p.Width, Height: p.Height, Parent: parent.impl,
		SoftwareSurface: p.SoftwareSurface,
		Popup: &backend.PopupSpec{Anchor: p.AnchorRect, AnchorEdge: p.Anchor, Gravity: p.Gravity, Offset: p.Offset,
			Adjust: p.Adjust, Grab: p.Grab}}
	return a.open(spec, parent)
}

func (a *App) open(spec backend.WindowSpec, parent *Window) (*Window, error) {
	spec.ID = a.nextID
	if spec.Title == "" && spec.AppID == "" {
		spec.AppID = defaultAppID()
	}
	a.creating, a.sized = spec.ID, false
	impl, err := a.be.NewWindow(spec)
	a.creating = 0
	if err != nil {
		return nil, wrapErr(err)
	}
	w := &Window{app: a, impl: impl, id: spec.ID, role: Role(spec.Role), parent: parent, appID: cmp.Or(spec.AppID, defaultAppID())}
	a.nextID++
	a.windows = append(a.windows, w)
	// Every window starts with its size, so that drawing on [event.Resize] draws
	// the first frame. A Wayland window has no size to draw at until the
	// compositor's first configure, which brings its own.
	if !a.sized && a.be.Kind() != backend.Wayland {
		st := impl.Snapshot()
		a.deliver(event.Resize{Target: event.Target{Window: w.id}, Width: st.Width, Height: st.Height})
	}
	return w, nil
}

// withModifiers gives a pointer, wheel or touch event that carries no
// modifiers (injected events, backends that do not report them) the
// modifiers held after the latest key event.
// asksForMenu reports the pointer gesture that opens a context menu by the
// system's own convention: Windows on releasing the right button (the moment of
// WM_CONTEXTMENU), the others on pressing it, and macOS also for a
// control-click.
func (a *App) asksForMenu(e event.PointerButton) bool {
	switch a.be.Kind() {
	case backend.Win32:
		return !e.Down && e.Button == event.ButtonRight
	case backend.Cocoa:
		if e.Button == event.ButtonLeft && e.Modifiers&keys.Control != 0 {
			return e.Down
		}
	}
	return e.Down && e.Button == event.ButtonRight
}

func (a *App) withModifiers(ev event.Event) event.Event {
	m := a.input.Modifiers()
	if m == 0 {
		return ev
	}
	switch e := ev.(type) {
	case event.PointerMove:
		if e.Modifiers == 0 {
			e.Modifiers = m
		}
		return e
	case event.PointerButton:
		if e.Modifiers == 0 {
			e.Modifiers = m
		}
		return e
	case event.Scroll:
		if e.Modifiers == 0 {
			e.Modifiers = m
		}
		return e
	case event.Touch:
		if e.Modifiers == 0 {
			e.Modifiers = m
		}
		return e
	}
	return ev
}
