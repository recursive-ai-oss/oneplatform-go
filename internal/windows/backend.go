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
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/winshare"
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

// task is work for the loop thread. A call has a goroutine waiting for it.
type task struct {
	run  func()
	call bool
}

// be is one message loop thread with its windows.
type be struct {
	cfg  backend.Config
	inst uintptr
	ctl  uintptr // message-only window that receives tasks
	// watcher is a top-level window that is never shown: only such a window is
	// sent the broadcasts about the screens.
	watcher uintptr
	done    chan struct{}
	closed  atomic.Bool

	taskMu sync.Mutex
	tasks  []task

	// closing is set once Close has been called.
	closing atomic.Bool

	// dragging is set while a drag the program started is running.
	dragging atomic.Bool
	in       *backend.Inbox

	// Used only on the loop thread.
	wins map[uintptr]*win
	// grabber is the popup holding the pointer capture, if any.
	grabber *win
	keyst   keys.State
	clip    *clipboard
	dpi     uint32
	watch   backend.DisplayWatch
	session session
	// look is what lookChanged was last told; nil until the first read.
	look        appearance.Settings
	lookChanged func(appearance.Settings)
	// taskbarList is the shell's ITaskbarList3, made on first use.
	taskbarList uintptr
	// buttonCreated is the "TaskbarButtonCreated" message.
	buttonCreated uint32
	// runOnWindow asks a window to run work queued for its thread.
	runOnWindow uint32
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
	b := &be{cfg: cfg, done: make(chan struct{}), in: backend.NewInbox(),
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
	b.runOnWindow = winshare.Message()
	b.buttonCreated = w32.RegisterWindowMessage("TaskbarButtonCreated")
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
	var err error
	if b.ctl, err = b.newControl(w32.HWND_MESSAGE, 0); err != nil {
		return err
	}
	if b.watcher, err = b.newControl(0, w32.WS_POPUP); err != nil {
		w32.DestroyWindow(b.ctl)
		return err
	}
	b.watch.Changed(displays()) // what later news is compared with
	b.dpi = w32.GetDpiForSystem()
	b.clip = &clipboard{b: b}
	return nil
}

// newControl makes a hidden window served by ctlProc.
func (b *be) newControl(parent uintptr, style uint32) (uintptr, error) {
	cn := w32.UTF16(controlClass)
	registry.mu.Lock()
	registry.pendingCtl = b
	registry.mu.Unlock()
	h, err := w32.CreateWindowEx(0, &cn[0], &cn[0], style, 0, 0, 0, 0, parent, 0, b.inst)
	registry.mu.Lock()
	registry.pendingCtl = nil
	registry.mu.Unlock()
	return h, err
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
	if msg == wmQueryEndSession || msg == wmEndSession {
		if w != nil {
			return w.b.endSession(msg, wp)
		}
		if c != nil {
			return c.endSession(msg, wp)
		}
	}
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
			t.run()
		}
	case msgQuit:
		for _, w := range b.winList() {
			w.destroy()
		}
		b.clip.release()
		if b.taskbarList != 0 {
			w32.Release(b.taskbarList)
			b.taskbarList = 0
		}
		w32.DestroyWindow(b.watcher)
		w32.DestroyWindow(h)
		return 0
	case wmSysColorChange, wmThemeChanged, wmColorizationChange:
		if h == b.watcher {
			b.checkLook()
			return 0
		}
	case wmDisplayChange, wmSettingChange, w32.WM_DPICHANGED:
		if h == b.watcher {
			if msg == wmSettingChange {
				b.checkLook()
			}
			b.checkDisplays()
			return 0
		}
	case w32.WM_CLOSE:
		// Ending a program closes its top-level windows; this one stays until
		// the backend closes.
		return 0
	case w32.WM_DESTROY:
		registry.mu.Lock()
		delete(registry.ctls, h)
		registry.mu.Unlock()
		if h == b.ctl {
			w32.PostQuitMessage(0)
		}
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
	b.tasks = append(b.tasks, task{func() { fn(); close(done) }, true})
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
	b.tasks = append(b.tasks, task{run: fn})
	b.taskMu.Unlock()
	w32.PostMessage(b.ctl, msgTasks, 0, 0)
}

// runCalls runs the queued calls, in order, and leaves the posted work. Called
// on the loop thread.
func (b *be) runCalls() {
	for {
		b.taskMu.Lock()
		i := slices.IndexFunc(b.tasks, func(t task) bool { return t.call })
		if i < 0 {
			b.taskMu.Unlock()
			return
		}
		t := b.tasks[i]
		b.tasks = slices.Delete(b.tasks, i, i+1)
		b.taskMu.Unlock()
		t.run()
	}
}

// emit queues an event for Pump. Called on the loop thread.
func (b *be) emit(e event.Event) { b.in.Put(e) }

func (b *be) drain() int {
	evs := b.in.Take()
	for _, e := range evs {
		if a, ok := e.(applied); ok {
			a.apply()
			e = a.Event
		}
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
	err := b.in.Wait(ctx, timeout, b.done)
	if ctx.Err() == nil {
		b.drain()
	}
	return err
}

// Wake makes a Pump in progress, or the next one, return.
func (b *be) Wake() { b.in.Wake() }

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
	b.closing.Store(true)
	w32.PostMessage(b.ctl, msgQuit, 0, 0)
	select {
	case <-b.done:
	case <-time.After(5 * time.Second):
	}
	b.drain()
	return nil
}
