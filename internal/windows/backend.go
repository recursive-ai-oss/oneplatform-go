//go:build windows

// Package windows is the Windows backend: top-level windows, input, IME, the
// clipboard and pixel presentation through Win32, called by package
// internal/ffi/windows.
//
// Threading. Win32 ties a window to the thread that created it, so the
// backend runs one goroutine locked to an OS thread that owns every window and
// runs the message loop. Methods called from any goroutine post a task to it
// and wait. Window procedures queue events; [Backend.Pump] delivers them to
// the sink on the caller's goroutine, as the backend seam requires.
package windows

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

func init() { backend.Register(backend.Win32, newBackend) }

const (
	msgTasks = w32.WM_APP + 1 // run queued tasks
	msgQuit  = w32.WM_APP + 2 // destroy everything and leave the loop

	windowClass  = "OnePlatform.Window"
	controlClass = "OnePlatform.Control"
)

// maxQueuedEvents bounds events waiting for Pump; the oldest mouse motion is
// dropped first when a program stops pumping.
const maxQueuedEvents = 1 << 16

// be is one message loop thread with its windows.
type be struct {
	cfg    backend.Config
	inst   uintptr
	ctl    uintptr // message-only window that receives tasks
	done   chan struct{}
	closed atomic.Bool

	taskMu sync.Mutex
	tasks  []func()

	evMu   sync.Mutex
	evs    []event.Event
	notify chan struct{}
	wake   chan struct{}

	// Used only on the loop thread.
	wins map[uintptr]*win
	// grabber is the popup holding the pointer capture, if any.
	grabber *win
	keyst   keys.State
	clip    *clipboard
	dpi     uint32
}

// registry maps handles to their owners for the single window procedure.
var registry struct {
	mu         sync.Mutex
	wins       map[uintptr]*win
	ctls       map[uintptr]*be
	pending    *win // window being created, until its handle is known
	pendingCtl *be
	classes    sync.Once
	classErr   error
	proc       uintptr
}

func newBackend(cfg backend.Config) (backend.Backend, error) {
	b := &be{cfg: cfg, done: make(chan struct{}), notify: make(chan struct{}, 1), wake: make(chan struct{}, 1),
		wins: map[uintptr]*win{}}
	ready := make(chan error, 1)
	go b.run(ready)
	if err := <-ready; err != nil {
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	return b, nil
}

func (b *be) Kind() backend.Kind { return backend.Win32 }

// run is the loop thread.
func (b *be) run(ready chan<- error) {
	runtime.LockOSThread()
	defer close(b.done)
	if err := b.setup(); err != nil {
		ready <- err
		return
	}
	ready <- nil
	var m w32.Msg
	for w32.GetMessage(&m) {
		w32.TranslateMessage(&m)
		w32.DispatchMessage(&m)
	}
	b.closed.Store(true)
}

func (b *be) setup() error {
	w32.SetPerMonitorDPIAwareV2() // fails harmlessly when a manifest decided already
	b.inst = w32.ModuleHandle()
	registry.classes.Do(func() {
		registry.proc = w32.NewCallback(dispatch)
		registry.wins = map[uintptr]*win{}
		registry.ctls = map[uintptr]*be{}
		for _, name := range []string{windowClass, controlClass} {
			cn := w32.UTF16(name)
			c := w32.WndClassEx{Style: w32.CS_HREDRAW | w32.CS_VREDRAW, WndProc: registry.proc, Instance: b.inst,
				Cursor: w32.LoadCursor(w32.IDC_ARROW), Background: 6, ClassName: &cn[0]} // COLOR_WINDOW+1
			if name == controlClass {
				c.Style, c.Background = 0, 0
			}
			if _, err := w32.RegisterClassEx(&c); err != nil {
				registry.classErr = err
				return
			}
		}
	})
	if registry.classErr != nil {
		return registry.classErr
	}
	cn := w32.UTF16(controlClass)
	registry.mu.Lock()
	registry.pendingCtl = b
	registry.mu.Unlock()
	h, err := w32.CreateWindowEx(0, &cn[0], &cn[0], 0, 0, 0, 0, 0, w32.HWND_MESSAGE, 0, b.inst)
	registry.mu.Lock()
	registry.pendingCtl = nil
	registry.mu.Unlock()
	if err != nil {
		return err
	}
	b.ctl = h
	b.dpi = w32.GetDpiForSystem()
	b.clip = &clipboard{b: b}
	return nil
}

// dispatch is the one window procedure of the process.
func dispatch(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	registry.mu.Lock()
	w := registry.wins[h]
	c := registry.ctls[h]
	if w == nil && c == nil {
		if registry.pending != nil {
			w = registry.pending
			if w.hwnd == 0 {
				w.hwnd = h
			}
			registry.wins[h] = w
		} else if registry.pendingCtl != nil {
			c = registry.pendingCtl
			registry.ctls[h] = c
		}
	}
	registry.mu.Unlock()
	switch {
	case w != nil:
		return w.proc(msg, wp, lp)
	case c != nil:
		return c.ctlProc(h, msg, wp, lp)
	}
	return w32.DefWindowProc(h, msg, wp, lp)
}

func (b *be) ctlProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case msgTasks:
		for {
			b.taskMu.Lock()
			if len(b.tasks) == 0 {
				b.taskMu.Unlock()
				return 0
			}
			t := b.tasks[0]
			b.tasks = b.tasks[1:]
			b.taskMu.Unlock()
			t()
		}
	case msgQuit:
		for _, w := range b.winList() {
			w.destroy()
		}
		b.clip.release()
		w32.DestroyWindow(h)
		return 0
	case w32.WM_DESTROY:
		registry.mu.Lock()
		delete(registry.ctls, h)
		registry.mu.Unlock()
		w32.PostQuitMessage(0)
		return 0
	}
	return w32.DefWindowProc(h, msg, wp, lp)
}

func (b *be) winList() []*win {
	out := make([]*win, 0, len(b.wins))
	for _, w := range b.wins {
		out = append(out, w)
	}
	return out
}

// do runs fn on the loop thread and waits; it reports false when the loop has ended.
func (b *be) do(fn func()) bool {
	if b.closed.Load() {
		return false
	}
	done := make(chan struct{})
	b.taskMu.Lock()
	b.tasks = append(b.tasks, func() { fn(); close(done) })
	b.taskMu.Unlock()
	if !w32.PostMessage(b.ctl, msgTasks, 0, 0) {
		return false
	}
	select {
	case <-done:
		return true
	case <-b.done:
		return false
	}
}

// post runs fn on the loop thread without waiting.
func (b *be) post(fn func()) {
	if b.closed.Load() {
		return
	}
	b.taskMu.Lock()
	b.tasks = append(b.tasks, fn)
	b.taskMu.Unlock()
	w32.PostMessage(b.ctl, msgTasks, 0, 0)
}

// emit queues an event for Pump. Called on the loop thread.
func (b *be) emit(e event.Event) {
	b.evMu.Lock()
	if len(b.evs) >= maxQueuedEvents {
		// A program that stopped pumping must not grow memory without bound:
		// drop pointer motion first, then the oldest event.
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
	b.evMu.Unlock()
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func (b *be) drain() int {
	b.evMu.Lock()
	evs := b.evs
	b.evs = nil
	b.evMu.Unlock()
	for _, e := range evs {
		if b.cfg.Sink != nil {
			b.cfg.Sink(e)
		}
	}
	return len(evs)
}

// Pump delivers queued events, waiting up to timeout for the first.
func (b *be) Pump(ctx context.Context, timeout time.Duration) error {
	if b.drain() > 0 || timeout < 0 {
		return ctx.Err()
	}
	if b.closed.Load() {
		return backend.ErrClosed
	}
	select {
	case <-b.wake:
		return nil
	default:
	}
	var tc <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		tc = t.C
	}
	select {
	case <-b.notify:
		b.drain()
	case <-b.wake:
	case <-tc:
	case <-b.done:
		b.drain()
		return backend.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

// Wake makes a Pump in progress, or the next one, return.
func (b *be) Wake() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// WorkAreas returns every monitor's work area, the primary first.
func (b *be) WorkAreas() []placement.Rect {
	var out []placement.Rect
	b.do(func() {
		for _, m := range w32.MonitorInfos() {
			out = append(out, placement.Rect{X: int(m.Work.Left), Y: int(m.Work.Top), Width: m.Work.W(), Height: m.Work.H()})
		}
	})
	return out
}

func (b *be) Clipboard() backend.Clipboard { return b.clip }

// Close destroys every window and ends the loop.
func (b *be) Close() error {
	if b.closed.Load() {
		return nil
	}
	w32.PostMessage(b.ctl, msgQuit, 0, 0)
	select {
	case <-b.done:
	case <-time.After(5 * time.Second):
	}
	b.drain()
	return nil
}
