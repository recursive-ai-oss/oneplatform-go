//go:build windows

package power

// Windows tells a top-level window of sleep and wake (WM_POWERBROADCAST) and,
// once asked, of the lock screen (WM_WTSSESSION_CHANGE). Idle time comes from
// GetLastInputInfo, mains or battery from GetSystemPowerStatus, and a hold is
// a power request, which powercfg /requests lists with its reason.

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winshell"
)

// https://learn.microsoft.com/windows/win32/power/wm-powerbroadcast and
// https://learn.microsoft.com/windows/win32/termserv/wm-wtssession-change
const (
	wmPowerBroadcast   = 0x0218
	wmWTSSessionChange = 0x02B1

	pbtSuspend         = 0x4
	pbtResumeSuspend   = 0x7
	pbtStatusChange    = 0xA
	pbtResumeAutomatic = 0x12

	wtsLock   = 0x7
	wtsUnlock = 0x8
)

type windows struct {
	loop    *winshell.Loop // nil where no window could be made
	caps    []Capability
	events  chan Event
	quit    chan struct{}
	closing sync.Once
}

func open(_ context.Context, m *Monitor) (backend, error) {
	w := &windows{events: make(chan Event, 64), quit: make(chan struct{})}
	if w32.PowerRequestSupported() {
		w.caps = append(w.caps, CapInhibit)
	}
	if _, ok := w32.IdleTime(); ok {
		w.caps = append(w.caps, CapIdle)
	}
	source, known := powerSource()
	// The starting source is state, not a change.
	m.mu.Lock()
	m.source = source
	m.mu.Unlock()
	loop, err := winshell.New()
	if err != nil {
		return w, nil
	}
	w.loop = loop
	// Events are delivered off the window's thread, so that a handler may
	// close the monitor.
	go func() {
		for {
			select {
			case <-w.quit:
				return
			case e := <-w.events:
				m.Report(e)
			}
		}
	}()
	var locks bool
	loop.Do(func() { locks = w32.WatchSession(loop.Window(), true) })
	if loop.Listen(w.message) {
		w.caps = append(w.caps, CapSleep)
		if locks {
			w.caps = append(w.caps, CapLock)
		}
		if known {
			w.caps = append(w.caps, CapSource)
		}
	}
	return w, nil
}

// message runs on the window's thread.
func (w *windows) message(msg uint32, wp, _ uintptr) {
	var e Event
	switch {
	case msg == wmPowerBroadcast && wp == pbtSuspend:
		e.Kind = Suspending
	case msg == wmPowerBroadcast && (wp == pbtResumeAutomatic || wp == pbtResumeSuspend):
		e.Kind = Resumed
	case msg == wmPowerBroadcast && wp == pbtStatusChange:
		source, ok := powerSource()
		if !ok {
			return
		}
		e = Event{Kind: SourceChanged, Source: source}
	case msg == wmWTSSessionChange && wp == wtsLock:
		e.Kind = ScreenLocked
	case msg == wmWTSSessionChange && wp == wtsUnlock:
		e.Kind = ScreenUnlocked
	default:
		return
	}
	select {
	case w.events <- e:
	case <-w.quit:
	}
}

func powerSource() (Source, bool) {
	s, ok := w32.SystemPowerStatus()
	switch {
	case ok && s.ACLine == 0:
		return Battery, true
	case ok && s.ACLine == 1:
		return Mains, true
	}
	return SourceUnknown, false
}

func (w *windows) capabilities() []Capability { return slices.Clone(w.caps) }

func (w *windows) inhibit(_ context.Context, h Hold, reason string) (func() error, error) {
	release, err := w32.PowerRequest(reason, h == Display)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	// A second release must not close a handle the system has given out again.
	return sync.OnceValue(release), nil
}

func (w *windows) idle(_ context.Context, threshold time.Duration) (bool, error) {
	away, ok := w32.IdleTime()
	if !ok {
		return false, ErrUnavailable
	}
	return away >= threshold, nil
}

func (w *windows) percent(context.Context) (int, bool) {
	s, ok := w32.SystemPowerStatus()
	// BatteryFlag 128 is a machine without a battery.
	if !ok || s.BatteryFlag&128 != 0 || s.BatteryPercent > 100 {
		return 0, false
	}
	return int(s.BatteryPercent), true
}

func (w *windows) close() error {
	w.closing.Do(func() {
		close(w.quit)
		if w.loop != nil {
			w.loop.Do(func() { w32.WatchSession(w.loop.Window(), false) })
			w.loop.Close()
		}
	})
	return nil
}

func (w *windows) idleTime(context.Context) (time.Duration, error) {
	away, ok := w32.IdleTime()
	if !ok {
		return 0, ErrUnavailable
	}
	return away, nil
}
