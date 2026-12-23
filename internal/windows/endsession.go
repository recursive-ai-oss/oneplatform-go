//go:build windows

package windows

import (
	"time"

	"recursiveai.org/go/oneplatform/event"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const (
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmQuitMessage     = 0x0012

	// sessionGrace is how long the answer to WM_ENDSESSION waits for the
	// program to save and close, under the five seconds after which Windows
	// calls a window hung.
	sessionGrace = 4 * time.Second
)

// endSession serves the two session messages for any window of the backend.
// Called on the loop thread.
func (b *be) endSession(msg uint32, wp uintptr) uintptr {
	if msg == wmQueryEndSession {
		if b.session.query() {
			b.emit(event.Lifecycle{State: event.SessionEnding})
		}
		return 1 // TRUE: the session may end
	}
	if b.session.end(wp != 0) {
		b.emit(event.QuitRequested{})
		b.awaitClose()
	}
	return 0
}

// awaitClose keeps the loop running until the program closes the backend or the
// grace runs out. The process may be ended as soon as WM_ENDSESSION is
// answered, and the program hears the news on another goroutine.
func (b *be) awaitClose() {
	var m w32.Msg
	for deadline := time.Now().Add(sessionGrace); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for w32.PeekMessage(&m, true) {
			if m.Message == wmQuitMessage {
				w32.PostQuitMessage(0) // for the loop outside this one
				return
			}
			w32.TranslateMessage(&m)
			w32.DispatchMessage(&m)
		}
	}
}
