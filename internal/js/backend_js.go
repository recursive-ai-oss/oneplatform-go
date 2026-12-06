//go:build js && wasm

package jsbackend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"syscall/js"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

// DefaultCanvasID is the canvas a window uses when the program names none.
const DefaultCanvasID = "oneplatform-canvas"

// ErrNoCanvas means the page has no canvas element with the requested id.
var ErrNoCanvas = errors.New("oneplatform: no canvas element with that id on the page")

// ErrOneWindow means a browser page has exactly one window.
var ErrOneWindow = errors.New("oneplatform: a browser page has one window")

func init() {
	backend.Register(backend.Browser, func(c backend.Config) (backend.Backend, error) { return newBackend(c) })
}

// be is the browser backend. Page callbacks run on goroutines of their own
// (syscall/js) and only queue events; Pump hands them to the sink on the
// goroutine that pumps. No lock is held across a call into JavaScript,
// because JavaScript may call a listener back before the call returns, on the
// same goroutine.
type be struct {
	cfg      backend.Config
	canvasID string

	mu    sync.Mutex
	queue []event.Event
	mods  []keys.Modifiers // modifiers of each mouse pointer and wheel event queued, in order
	win   *window
	pads  *padSet
	clip  *clip
	done  chan struct{}
	wake  chan struct{}
	funcs []js.Func
	shut  bool
}

var (
	curMu sync.Mutex
	cur   *be
)

func newBackend(c backend.Config) (*be, error) {
	id := c.DisplayName
	if id == "" {
		id = DefaultCanvasID
	}
	if !js.Global().Get("document").Call("getElementById", id).Truthy() {
		return nil, fmt.Errorf("%w: %q", ErrNoCanvas, id)
	}
	b := &be{cfg: c, canvasID: id, pads: newPadSet(), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	b.clip = &clip{b: b}
	curMu.Lock()
	cur = b
	curMu.Unlock()
	go b.padLoop()
	return b, nil
}

// Current returns the running browser backend's controls, or nil.
func current() *be {
	curMu.Lock()
	defer curMu.Unlock()
	return cur
}

func (b *be) Kind() backend.Kind { return backend.Browser }

// listen registers fn for a DOM event on target and keeps it alive until the
// backend closes.
func (b *be) listen(target js.Value, typ string, capture, passive bool, fn func(e js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			fn(args[0])
		}
		return nil
	})
	opts := map[string]any{"passive": passive, "capture": capture}
	target.Call("addEventListener", typ, f, opts)
	b.mu.Lock()
	b.funcs = append(b.funcs, f)
	b.mu.Unlock()
}

// push queues an event for the next Pump.
func (b *be) push(ev event.Event) {
	b.mu.Lock()
	if !b.shut && len(b.queue) < 1<<16 {
		b.queue = append(b.queue, ev)
	}
	b.mu.Unlock()
	b.Wake()
}

// pushMouse queues a mouse pointer or wheel event and records the modifiers it
// carried; see PointerModifiers.
func (b *be) pushMouse(ev event.Event, m keys.Modifiers) {
	b.mu.Lock()
	if !b.shut && len(b.queue) < 1<<16 {
		b.queue = append(b.queue, ev)
		if len(b.mods) < 1<<16 {
			b.mods = append(b.mods, m)
		}
	}
	b.mu.Unlock()
	b.Wake()
}

func (b *be) Wake() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// Pump delivers queued events. With a negative timeout it gives the page's
// event loop one turn first, so a program that polls still sees input: a
// goroutine that never blocks would starve JavaScript.
func (b *be) Pump(ctx context.Context, timeout time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !b.pending() {
		switch {
		case timeout < 0:
			time.Sleep(time.Millisecond)
		default:
			var tc <-chan time.Time
			if timeout > 0 {
				t := time.NewTimer(timeout)
				defer t.Stop()
				tc = t.C
			}
			select {
			case <-b.wake:
			case <-tc:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	b.mu.Lock()
	q := b.queue
	b.queue = nil
	b.mu.Unlock()
	for _, ev := range q {
		b.cfg.Sink(ev)
	}
	return nil
}

func (b *be) pending() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.queue) > 0
}

func (b *be) NewWindow(spec backend.WindowSpec) (backend.Window, error) {
	b.mu.Lock()
	if b.win != nil {
		b.mu.Unlock()
		return nil, ErrOneWindow
	}
	b.mu.Unlock()
	w, err := newWindow(b, spec)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.win = w
	b.mu.Unlock()
	return w, nil
}

func (b *be) WorkAreas() []placement.Rect {
	w, h := js.Global().Get("innerWidth").Int(), js.Global().Get("innerHeight").Int()
	return []placement.Rect{{Width: w, Height: h}}
}

func (b *be) Clipboard() backend.Clipboard { return b.clip }

func (b *be) Close() error {
	b.mu.Lock()
	if b.shut {
		b.mu.Unlock()
		return nil
	}
	b.shut = true
	w := b.win
	b.mu.Unlock()
	close(b.done)
	if w != nil {
		w.Close()
	}
	b.mu.Lock()
	fs := b.funcs
	b.funcs = nil
	b.mu.Unlock()
	// Listeners were removed by the window; release the Go side.
	for _, f := range fs {
		f.Release()
	}
	curMu.Lock()
	if cur == b {
		cur = nil
	}
	curMu.Unlock()
	return nil
}

// padLoop polls the page's gamepads. The Gamepad API has no change events for
// buttons and axes, only a state that is read; the loop reads it often while a
// pad is connected and seldom otherwise, and never uses animation frames, so
// an idle page asks the browser for none.
func (b *be) padLoop() {
	for {
		b.mu.Lock()
		busy := len(b.pads.byIdx) > 0
		b.mu.Unlock()
		d := 250 * time.Millisecond
		if busy {
			d = 16 * time.Millisecond
		}
		select {
		case <-b.done:
			return
		case <-time.After(d):
		}
		snaps := readPads()
		b.mu.Lock()
		evs := b.pads.poll(snaps)
		b.mu.Unlock()
		for _, e := range evs {
			b.push(e)
		}
	}
}

// readPads reads the pad provider: oneplatform.gamepads on the page when a
// script installed one (a test or a polyfill), navigator.getGamepads
// otherwise.
func readPads() []padSnapshot {
	g := js.Global()
	var list js.Value
	if o := g.Get("oneplatform"); o.Truthy() && o.Get("gamepads").Type() == js.TypeFunction {
		list = o.Call("gamepads")
	} else if nav := g.Get("navigator"); nav.Get("getGamepads").Type() == js.TypeFunction {
		list = nav.Call("getGamepads")
	}
	if !list.Truthy() {
		return nil
	}
	n := list.Length()
	if n > maxPads {
		n = maxPads
	}
	var out []padSnapshot
	for i := 0; i < n; i++ {
		p := list.Index(i)
		if !p.Truthy() {
			continue
		}
		s := padSnapshot{Index: p.Get("index").Int(), Connected: p.Get("connected").Truthy(),
			ID: clipText(p.Get("id").String(), 512), Mapping: p.Get("mapping").String()}
		bs := p.Get("buttons")
		for j := 0; j < min(bs.Length(), maxPadButtons); j++ {
			bt := bs.Index(j)
			s.Buttons = append(s.Buttons, padButton{Pressed: bt.Get("pressed").Truthy(), Value: bt.Get("value").Float()})
		}
		as := p.Get("axes")
		for j := 0; j < min(as.Length(), maxPadAxes); j++ {
			s.Axes = append(s.Axes, as.Index(j).Float())
		}
		out = append(out, s)
	}
	return out
}

// Gamepad is a connected pad as the page reports it.
type Gamepad struct {
	// Name is Gamepad.id.
	Name string
	// Mapped is true when the browser reports the standard mapping.
	Mapped bool
	// CanRumble is always false: the browser host does not drive motors.
	CanRumble bool
	// State is the pad on the standard layout.
	State gamepad.State
}

// PadState returns the pad in a page gamepad slot.
func PadState(slot int) (Gamepad, bool) {
	b := current()
	if b == nil {
		return Gamepad{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.pads.info(slot)
	if !ok {
		return Gamepad{}, false
	}
	return Gamepad{Name: p.Name, Mapped: p.Mapped, CanRumble: p.CanRumble, State: p.State}, true
}

// SetDeadZones sets the dead zones applied to pad sticks and triggers. The
// browser reports the Standard Gamepad layout with the device's own
// calibration, so the default is none.
func SetDeadZones(stick, trigger float64) {
	if b := current(); b != nil {
		b.mu.Lock()
		b.pads.dz = gamepad.DeadZones{Stick: stick, Trigger: trigger}
		b.mu.Unlock()
	}
}

// PointerModifiers returns, and forgets, the modifiers each mouse pointer and
// wheel event carried since the last call, in delivery order.
func PointerModifiers() []keys.Modifiers {
	b := current()
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m := b.mods
	b.mods = nil
	return m
}

// CanvasOf returns the canvas of the window with the native handle h.
func CanvasOf(h backend.Handle) (js.Value, bool) {
	b := current()
	if b == nil || h.Kind != backend.Browser {
		return js.Undefined(), false
	}
	b.mu.Lock()
	w := b.win
	b.mu.Unlock()
	if w == nil || uint64(w.id) != h.Window {
		return js.Undefined(), false
	}
	return w.canvas, true
}

// Hints are the on-screen keyboard hints of a text input request.
type Hints struct {
	// Keyboard is 0 text, 1 email, 2 number, 3 phone, 4 url, 5 password.
	Keyboard int
	// ReturnKey is 0 default, 1 done, 2 go, 3 next, 4 search, 5 send, 6 new line.
	ReturnKey   int
	Autocorrect bool
}

// SetTextInputHints sets the hints the next text input request of the window
// with handle h applies; they reset when text input stops.
func SetTextInputHints(h backend.Handle, hints Hints) bool {
	b := current()
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.win == nil || uint64(b.win.id) != h.Window {
		return false
	}
	b.win.hints = hints
	return true
}
