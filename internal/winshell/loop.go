//go:build windows

// Package winshell runs the desktop services of a Windows program on a
// thread of their own: notification-area icons with their menus and balloons,
// and global hotkeys. Win32 delivers their messages to the thread that made
// the window, so one goroutine locked to an OS thread owns a hidden window
// and every call from another goroutine is posted to it.
package winshell

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/internal/winmenu"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// EventKind says what happened.
type EventKind uint8

// Event kinds.
const (
	TrayActivate EventKind = iota + 1
	TraySecondary
	TrayMenuItem
	BalloonClicked
	BalloonClosed
	HotkeyPressed
	HotkeyReleased
)

// Event is something the user did. It is delivered on the loop thread, so a
// receiver must not block.
type Event struct {
	Kind EventKind
	// ID is the menu item id, the notification id or the hotkey id.
	ID   string
	X, Y int
}

// ErrClosed is returned by calls on a closed Loop.
var ErrClosed = errors.New("winshell: closed")

const (
	msgTasks = w32.WM_APP + 1
	msgTray  = w32.WM_APP + 2

	wmContextMenu = 0x007B
	wmMButtonUp   = 0x0208
	wmRButtonUp   = 0x0205
	wmTimer       = 0x0113
	wmDestroy     = 0x0002
	wmClose       = 0x0010

	className = "OnePlatform.Shell"
)

var (
	regMu   sync.Mutex
	loops   = map[uintptr]*Loop{}
	pending *Loop
	once    sync.Once
	procPtr uintptr
	clsErr  error
)

// Loop is one message-loop thread with its hidden window.
type Loop struct {
	hwnd   uintptr
	done   chan struct{}
	closed atomic.Bool

	taskMu sync.Mutex
	tasks  []func()

	// Loop-thread state.
	trays    map[uint32]*Tray
	nextTray uint32
	hotkeys  map[int]*hotkey
	nextHK   int
	taskbar  uint32
	tracking bool
	listen   func(msg uint32, wp, lp uintptr)
}

// New starts a loop thread.
func New() (*Loop, error) {
	l := &Loop{done: make(chan struct{}), trays: map[uint32]*Tray{}, hotkeys: map[int]*hotkey{}, nextTray: 1}
	ready := make(chan error, 1)
	go l.run(ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Loop) run(ready chan<- error) {
	runtime.LockOSThread()
	defer close(l.done)
	once.Do(func() {
		procPtr = w32.NewCallback(dispatch)
		cn := w32.UTF16(className)
		c := w32.WndClassEx{WndProc: procPtr, Instance: w32.ModuleHandle(), ClassName: &cn[0]}
		_, clsErr = w32.RegisterClassEx(&c)
	})
	if clsErr != nil {
		ready <- clsErr
		return
	}
	cn := w32.UTF16(className)
	regMu.Lock()
	pending = l
	regMu.Unlock()
	// A hidden top-level window rather than a message-only one: the shell
	// sends TaskbarCreated to top-level windows only, and a menu needs a
	// window that may take the foreground.
	const wsPopup, exToolWindow = 0x80000000, 0x80
	h, err := w32.CreateWindowEx(exToolWindow, &cn[0], &cn[0], wsPopup, 0, 0, 0, 0, 0, 0, w32.ModuleHandle())
	regMu.Lock()
	pending = nil
	regMu.Unlock()
	if err != nil {
		ready <- err
		return
	}
	l.hwnd = h
	l.taskbar = w32.RegisterWindowMessage("TaskbarCreated")
	ready <- nil
	var m w32.Msg
	for w32.GetMessage(&m) {
		w32.TranslateMessage(&m)
		w32.DispatchMessage(&m)
	}
	l.closed.Store(true)
}

func dispatch(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	regMu.Lock()
	l := loops[h]
	if l == nil && pending != nil {
		l = pending
		loops[h] = l
	}
	regMu.Unlock()
	if l == nil {
		return w32.DefWindowProc(h, msg, wp, lp)
	}
	return l.proc(h, msg, wp, lp)
}

func (l *Loop) proc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	if l.listen != nil {
		l.listen(msg, wp, lp)
	}
	switch {
	case msg == msgTasks:
		for {
			l.taskMu.Lock()
			if len(l.tasks) == 0 {
				l.taskMu.Unlock()
				return 0
			}
			t := l.tasks[0]
			l.tasks = l.tasks[1:]
			l.taskMu.Unlock()
			t()
		}
	case msg == msgTray:
		l.onTray(wp, lp)
		return 0
	case msg == w32.WM_HOTKEY:
		l.onHotkey(int(wp))
		return 0
	case msg == wmTimer:
		l.onTimer(int(wp))
		return 0
	case msg == l.taskbar && l.taskbar != 0:
		for _, t := range l.trays {
			t.add() // Explorer restarted: its icons are gone
		}
		return 0
	case msg == wmClose:
		l.teardown()
		w32.DestroyWindow(h)
		return 0
	case msg == wmDestroy:
		regMu.Lock()
		delete(loops, h)
		regMu.Unlock()
		w32.PostQuitMessage(0)
		return 0
	}
	return w32.DefWindowProc(h, msg, wp, lp)
}

// teardown runs on the loop thread: it removes every icon and hotkey.
func (l *Loop) teardown() {
	for _, t := range l.trays {
		t.remove()
	}
	l.trays = map[uint32]*Tray{}
	for id, hk := range l.hotkeys {
		w32.UnregisterHotKey(l.hwnd, id)
		w32.KillTimer(l.hwnd, uintptr(hk.timer()))
	}
	l.hotkeys = map[int]*hotkey{}
}

// Do runs fn on the loop thread and waits; false when the loop has ended.
func (l *Loop) Do(fn func()) bool {
	if l.closed.Load() {
		return false
	}
	done := make(chan struct{})
	l.taskMu.Lock()
	l.tasks = append(l.tasks, func() { fn(); close(done) })
	l.taskMu.Unlock()
	if !w32.PostMessage(l.hwnd, msgTasks, 0, 0) {
		return false
	}
	select {
	case <-done:
		return true
	case <-l.done:
		return false
	}
}

// Listen shows fn every message of the loop's window, on the loop thread,
// before the loop handles it. fn must not wait for the loop.
func (l *Loop) Listen(fn func(msg uint32, wp, lp uintptr)) bool {
	return l.Do(func() { l.listen = fn })
}

// Window is the loop's hidden top-level window.
func (l *Loop) Window() uintptr { return l.hwnd }

// Close removes every icon and hotkey and ends the thread. It is safe to call
// more than once.
func (l *Loop) Close() {
	if l.closed.Load() {
		<-l.done
		return
	}
	w32.PostMessage(l.hwnd, wmClose, 0, 0)
	<-l.done
}

// menuHandle keeps a built menu with the items it came from.
type menuHandle struct {
	items []winmenu.Item
	m     *winmenu.Menu
}
