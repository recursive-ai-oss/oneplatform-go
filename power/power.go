// Package power reports what the machine and its user are doing (sleeping and
// waking, the screen locking, the user going idle, mains or battery) and holds
// the machine awake.
//
//	m, err := power.Watch(ctx, func(e power.Event) { ... })
//	defer m.Close()
//	release, err := m.Inhibit(ctx, power.Sleep, "Recording a meeting")
//
// Events are changes of state: a repeat of the current state is not an event.
// On Linux they come from systemd-logind, the screen saver service and UPower,
// on Windows and macOS from the system's own notifications. Capabilities says
// which of them this system has, and an event whose capability is missing never
// arrives. Other systems report no capability.
//
// A Monitor is safe for concurrent use.
package power

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// ErrUnavailable is matched by the errors for what this system cannot do.
var ErrUnavailable = errs.Unsupported("power: not available on this system")

// ErrInvalid is returned for an idle threshold outside one second to 24 hours,
// or a hold with no reason or one longer than [MaxReason] bytes.
var ErrInvalid = errors.New("power: invalid argument")

// MaxReason is the longest reason [Monitor.Inhibit] takes, in bytes.
const MaxReason = 256

// Kind is what changed.
type Kind uint8

// The kinds of event.
const (
	Suspending Kind = iota
	Resumed
	ScreenLocked
	ScreenUnlocked
	UserIdle
	UserActive
	SourceChanged
)

var kindNames = [...]string{"Suspending", "Resumed", "ScreenLocked", "ScreenUnlocked", "UserIdle", "UserActive", "PowerSourceChanged"}

// String returns the kind's name.
func (k Kind) String() string {
	if int(k) >= len(kindNames) {
		return "Unknown"
	}
	return kindNames[k]
}

// Source is what powers the machine.
type Source uint8

// The sources.
const (
	SourceUnknown Source = iota
	Mains
	Battery
)

// String returns "Unknown", "Mains" or "Battery".
func (s Source) String() string {
	switch s {
	case Mains:
		return "Mains"
	case Battery:
		return "Battery"
	}
	return "Unknown"
}

// Event is one change of state. Source is set for SourceChanged.
type Event struct {
	// Kind is what changed.
	Kind   Kind
	Source Source
}

// Capability names a kind of event or query this system supports.
type Capability string

// The capabilities.
const (
	CapSleep  Capability = "Sleep"
	CapLock   Capability = "Lock"
	CapIdle   Capability = "Idle"
	CapSource Capability = "PowerSource"
	// CapInhibit means Inhibit can hold something. A Linux session with only
	// org.freedesktop.ScreenSaver can hold the display, not Sleep.
	CapInhibit Capability = "Inhibit"
)

// Hold says what Inhibit keeps from happening.
type Hold uint8

// The holds.
const (
	// Sleep keeps the machine from suspending.
	Sleep Hold = iota
	// Display also keeps the screen on and the idle action from running.
	Display
)

// backend is one system's sources. It reports states through Monitor.Report.
type backend interface {
	capabilities() []Capability
	inhibit(ctx context.Context, h Hold, reason string) (func() error, error)
	// idle reports whether the user has been idle for at least threshold.
	idle(ctx context.Context, threshold time.Duration) (bool, error)
	// percent is the battery charge.
	percent(ctx context.Context) (int, bool)
	close() error
}

// idleClock is a backend that can also say how long the user has been away.
type idleClock interface {
	idleTime(ctx context.Context) (time.Duration, error)
}

// Monitor keeps the current state and calls its handler on each change.
type Monitor struct {
	handler func(Event)
	b       backend

	mu        sync.Mutex
	asleep    bool
	locked    bool
	idle      bool
	source    Source
	threshold time.Duration
	stopIdle  chan struct{}
	closed    bool
	simulated bool
}

// Watch starts watching the system. handler runs on a goroutine of the
// monitor, one event at a time per source. Where the system has nothing to
// watch, Watch still returns a monitor, with no capabilities.
func Watch(ctx context.Context, handler func(Event)) (*Monitor, error) {
	m := &Monitor{handler: handler}
	b, err := open(ctx, m)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.b = b
	m.mu.Unlock()
	return m, nil
}

// Simulated returns a monitor that watches nothing: Report feeds it, which is
// how tests and headless runs drive an app's power handling. It claims every
// capability that delivers events, and holds nothing.
func Simulated(handler func(Event)) *Monitor { return &Monitor{handler: handler, simulated: true} }

// Report takes a state as a system source would and calls the handler when it
// is a change. The machine starts awake, unlocked and in use, with an unknown
// power source.
func (m *Monitor) Report(e Event) {
	m.mu.Lock()
	var changed bool
	flag := func(p *bool, v bool) { changed, *p = *p != v, v }
	switch e.Kind {
	case Suspending:
		flag(&m.asleep, true)
	case Resumed:
		flag(&m.asleep, false)
	case ScreenLocked:
		flag(&m.locked, true)
	case ScreenUnlocked:
		flag(&m.locked, false)
	case UserIdle:
		// Idle is only reported once a threshold says what it means.
		if m.threshold > 0 {
			flag(&m.idle, true)
		}
	case UserActive:
		flag(&m.idle, false)
	case SourceChanged:
		changed, m.source = e.Source != m.source, e.Source
	}
	if m.closed {
		changed = false
	}
	m.mu.Unlock()
	if changed && m.handler != nil {
		m.handler(e)
	}
}

// Source returns the last known power source.
func (m *Monitor) Source() Source {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.source
}

// Capabilities lists what this system supports.
func (m *Monitor) Capabilities() []Capability {
	m.mu.Lock()
	b := m.b
	m.mu.Unlock()
	if b == nil {
		if m.simulated {
			return []Capability{CapSleep, CapLock, CapIdle, CapSource}
		}
		return nil
	}
	return b.capabilities()
}

// Battery returns the battery's charge in percent; ok is false on a machine
// without one, or that does not say.
func (m *Monitor) Battery(ctx context.Context) (percent int, ok bool) {
	m.mu.Lock()
	b := m.b
	m.mu.Unlock()
	if b == nil {
		return 0, false
	}
	return b.percent(ctx)
}

// IdleTime is how long there has been no input, anywhere in the session. It
// is [ErrUnavailable] where the system cannot say: a Wayland session without a
// screen saver service only reports crossings of a threshold (see
// [Monitor.SetIdleThreshold]), and a simulated monitor has no clock.
func (m *Monitor) IdleTime(ctx context.Context) (time.Duration, error) {
	m.mu.Lock()
	b := m.b
	m.mu.Unlock()
	if c, ok := b.(idleClock); ok {
		return c.idleTime(ctx)
	}
	return 0, ErrUnavailable
}

// SetIdleThreshold turns UserIdle and UserActive events on for that much time
// without input, one second to 24 hours, or off with zero; anything else is
// [ErrInvalid] and changes nothing. The system is asked every few seconds.
// Where the monitor has no [CapIdle], turning it on is [ErrUnavailable].
func (m *Monitor) SetIdleThreshold(d time.Duration) error {
	if d != 0 && (d < time.Second || d > 24*time.Hour) {
		return ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d != 0 && m.b != nil && !slices.Contains(m.b.capabilities(), CapIdle) {
		return ErrUnavailable
	}
	m.threshold = d
	if m.stopIdle != nil {
		close(m.stopIdle)
		m.stopIdle = nil
	}
	if d == 0 || m.b == nil || m.closed {
		return nil
	}
	stop, b := make(chan struct{}), m.b
	m.stopIdle = stop
	go func() {
		t := time.NewTicker(min(max(d/4, time.Second), 5*time.Second))
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			idle, err := b.idle(ctx, d)
			cancel()
			if err != nil {
				continue
			}
			k := UserActive
			if idle {
				k = UserIdle
			}
			m.Report(Event{Kind: k})
		}
	}()
	return nil
}

// IdleThreshold returns what SetIdleThreshold set.
func (m *Monitor) IdleThreshold() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.threshold
}

// Inhibit holds the machine awake until release is called or the process ends.
// A system with no way to hold returns ErrUnavailable.
func (m *Monitor) Inhibit(ctx context.Context, h Hold, reason string) (release func() error, err error) {
	if reason == "" || len(reason) > MaxReason || h > Display {
		return nil, ErrInvalid
	}
	m.mu.Lock()
	b := m.b
	m.mu.Unlock()
	if b == nil {
		return nil, ErrUnavailable
	}
	return b.inhibit(ctx, h, reason)
}

// Close stops watching. Holds taken with Inhibit stay until released.
func (m *Monitor) Close() error {
	_ = m.SetIdleThreshold(0)
	m.mu.Lock()
	m.closed = true
	b := m.b
	m.mu.Unlock()
	if b == nil {
		return nil
	}
	return b.close()
}
