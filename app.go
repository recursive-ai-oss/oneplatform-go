package oneplatform

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"runtime"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

// App is a connection to a window system: its windows, its event queue and
// the input held. Create one with [New], or let [Run] do it on a locked
// thread. An App is used from one goroutine; only [App.Wake] is safe from
// others.
type App struct {
	cfg     appConfig
	be      backend.Backend
	windows []*Window
	nextID  int
	queue   []event.Event
	head    int
	dropped int
	input   *Input
	inj     *Injector
	clip    *Clipboard
	dev     DeviceSource
	quit    bool
	closed  bool

	primaryTouch int
	hasPrimary   bool
	extensions   map[string]any
	err          error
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
	if cfg.devices != nil {
		src, err := cfg.devices(a.Wake)
		if err != nil {
			be.Close()
			return nil, err
		}
		a.dev = src
	}
	a.clip = &Clipboard{app: a}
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
func (a *App) Backend() BackendKind { return a.be.Kind() }

// Options reports the options the app was created with.
func (a *App) Options() AppOptions {
	return AppOptions{ServerDecorations: a.cfg.serverDecorations, TouchEmulation: a.cfg.touchEmulates,
		StickDeadZone: a.cfg.stickDeadZone, TriggerDeadZone: a.cfg.triggerDeadZone, DisplayName: a.cfg.displayName,
		GamepadDevices: a.cfg.gamepads, AccessoryApp: a.cfg.accessory}
}

// AppOptions is a read-back of the app's options.
type AppOptions struct {
	ServerDecorations, TouchEmulation, GamepadDevices, AccessoryApp bool
	StickDeadZone, TriggerDeadZone                                  float32
	DisplayName                                                     string
}

// Input returns the held-input state.
func (a *App) Input() *Input { return a.input }

// Injector returns the app's input injector.
func (a *App) Injector() *Injector { return a.inj }

// Clipboard returns the system clipboard.
func (a *App) Clipboard() *Clipboard { return a.clip }

// Windows lists the open windows, oldest first.
func (a *App) Windows() []*Window { return append([]*Window(nil), a.windows...) }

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

// Wake makes a blocked [App.Pump] return, or the next one that would block
// return at once. It is the only method safe from another goroutine.
func (a *App) Wake() { a.be.Wake() }

// Pump waits up to timeout for window-system activity and queues the events
// it brings. A negative timeout does not wait and zero waits until something
// happens or [App.Wake] is called. It returns ctx.Err() if ctx ends first.
func (a *App) Pump(ctx context.Context, timeout time.Duration) error {
	if a.closed {
		return ErrClosed
	}
	if a.head < len(a.queue) && timeout >= 0 {
		timeout = -1
	}
	if a.dev != nil && len(a.dev.Events()) > 0 && timeout >= 0 {
		timeout = -1
	}
	err := a.be.Pump(ctx, timeout)
	a.drainDevices()
	return err
}

// drainDevices delivers the events the device source has queued.
func (a *App) drainDevices() {
	if a.dev == nil {
		return
	}
	for {
		select {
		case ev, ok := <-a.dev.Events():
			if !ok {
				a.dev = nil
				return
			}
			a.deliver(ev)
		default:
			return
		}
	}
}

// DeviceSource returns the source added by [WithDeviceSource], or nil.
func (a *App) DeviceSource() DeviceSource { return a.dev }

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
			if err := a.Pump(ctx, 0); err != nil {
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
	ev = a.withModifiers(ev)
	switch e := ev.(type) {
	case event.QuitRequested:
		a.quit = true
	case event.PopupDismissed:
		a.forget(e.Window)
	case event.Resize:
		a.push(ev)
		for _, w := range a.windows {
			if w.id == e.Window && w.onResize != nil {
				w.onResize(e)
				break
			}
		}
		return
	case event.Touch:
		a.touch(e)
		return
	}
	a.push(ev)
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
	mv := event.PointerMove{Target: e.Target, X: e.X, Y: e.Y, DX: e.X - a.input.px, DY: e.Y - a.input.py, Pointer: e.Pointer, Modifiers: e.Modifiers}
	switch e.Phase {
	case event.TouchDown:
		a.input.fromTouch = true
		a.push(mv)
		a.push(event.PointerButton{Target: e.Target, Button: event.Left, Down: true, X: e.X, Y: e.Y, Pointer: e.Pointer, Modifiers: e.Modifiers})
	case event.TouchMove:
		a.push(mv)
	case event.TouchUp, event.TouchCancel:
		a.push(mv)
		a.push(event.PointerButton{Target: e.Target, Button: event.Left, Down: false, X: e.X, Y: e.Y, Pointer: e.Pointer, Modifiers: e.Modifiers})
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

func (a *App) forget(id int) {
	for i, w := range a.windows {
		if w.id == id {
			w.closed = true
			a.windows = append(a.windows[:i], a.windows[i+1:]...)
			return
		}
	}
}

// ResetForNewRun clears the queue, the held input and the quit request, so
// one process can run its program again (a test, or a host that restarts the
// app). Windows stay open.
func (a *App) ResetForNewRun() {
	clear(a.queue)
	a.queue, a.head, a.dropped = a.queue[:0], 0, 0
	a.input.reset()
	a.quit = false
	a.hasPrimary = false
	a.inj.keys = keys.State{}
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
	a.closed = true
	if a.dev != nil {
		errs = append(errs, a.dev.Close())
		a.dev = nil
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
	spec := backend.WindowSpec{Role: backend.Popup, Width: p.Width, Height: p.Height, Logical: true, Parent: parent.impl,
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
	impl, err := a.be.NewWindow(spec)
	if err != nil {
		return nil, wrapErr(err)
	}
	w := &Window{app: a, impl: impl, id: spec.ID, role: Role(spec.Role), parent: parent}
	a.nextID++
	a.windows = append(a.windows, w)
	return w, nil
}

// withModifiers gives a pointer, wheel or touch event that carries no
// modifiers (injected events, backends that do not report them) the
// modifiers held after the latest key event.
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
