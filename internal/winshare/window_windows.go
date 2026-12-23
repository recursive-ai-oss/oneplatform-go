//go:build windows

package winshare

import (
	"slices"
	"sync"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The window backend names its windows here, and runs what is queued for one
// when the window receives Message.
var state struct {
	sync.Mutex
	windows []uintptr
	queued  map[uintptr]func()
	next    uintptr
}

// Message is the window message that asks a window's procedure to call
// [Dispatch] with its wParam.
var Message = sync.OnceValue(func() uint32 { return w32.RegisterWindowMessage("OnePlatform.RunOnWindow") })

// Add names a window that can own the share interface.
func Add(h uintptr) {
	state.Lock()
	defer state.Unlock()
	state.windows = append(state.windows, h)
}

// Remove forgets a window.
func Remove(h uintptr) {
	state.Lock()
	defer state.Unlock()
	state.windows = slices.DeleteFunc(state.windows, func(o uintptr) bool { return o == h })
}

// Named reports whether h is a window of the program that was added.
func Named(h uintptr) bool {
	state.Lock()
	defer state.Unlock()
	return slices.Contains(state.windows, h)
}

// Window is the named window the person is using, else the newest one they can
// see.
func Window() (uintptr, bool) {
	front := w32.GetForegroundWindow()
	state.Lock()
	defer state.Unlock()
	if slices.Contains(state.windows, front) {
		return front, true
	}
	for _, h := range slices.Backward(state.windows) {
		if w32.IsWindowVisible(h) {
			return h, true
		}
	}
	return 0, false
}

// Post queues f for the window's thread; false means the window took nothing.
func Post(h uintptr, f func()) bool {
	state.Lock()
	if state.queued == nil {
		state.queued = map[uintptr]func(){}
	}
	state.next++
	key := state.next
	state.queued[key] = f
	state.Unlock()
	if w32.PostMessage(h, Message(), key, 0) {
		return true
	}
	Drop(key)
	return false
}

// Drop forgets queued work.
func Drop(key uintptr) {
	state.Lock()
	defer state.Unlock()
	delete(state.queued, key)
}

// Dispatch runs the work queued under key, once.
func Dispatch(key uintptr) {
	state.Lock()
	f := state.queued[key]
	delete(state.queued, key)
	state.Unlock()
	if f != nil {
		f()
	}
}
