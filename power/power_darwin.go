//go:build darwin && !ios && (amd64 || arm64)

package power

// macOS: holds are IOKit power assertions (IOPMLib.h), the power source and
// battery charge come from IOKit's power sources (IOPowerSources.h), the idle
// time from CGEventSourceSecondsSinceLastEventType, sleep and wake from
// NSWorkspace's notifications and the lock from the login window's
// distributed notifications. The notifications arrive while the main run loop
// turns.

import (
	"context"
	"encoding/binary"
	"fmt"
	"sync"
	"time"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const (
	assertionLevelOn = 255 // kIOPMAssertionLevelOn
	// maxAssertionName is the longest name, in characters, an assertion takes
	// (IOPMLib.h).
	maxAssertionName = 128
	// sourcePoll is how often the power source is asked for.
	sourcePoll = 5 * time.Second
	maxSources = 16
)

type macPower struct {
	caps     []Capability
	observer ns.ID // 0 when the main thread could not be reached
	events   chan Kind
	stop     chan struct{}
	once     sync.Once
}

// The observers of the open monitors and where each sends what it hears.
var (
	observersMu sync.Mutex
	observers   = map[ns.ID]chan Kind{}
)

func open(ctx context.Context, m *Monitor) (backend, error) {
	if ns.LoadFramework("IOKit") != nil {
		return nil, nil
	}
	p := &macPower{caps: []Capability{CapInhibit, CapIdle}, events: make(chan Kind, 64), stop: make(chan struct{})}
	if s := powerSource(); s != SourceUnknown {
		// The starting source is state, not a change.
		m.mu.Lock()
		m.source = s
		m.mu.Unlock()
		p.caps = append(p.caps, CapSource)
	}
	// A program whose main run loop is not turning would hear nothing, and is
	// told so by the missing capabilities.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var failed error
	if macwin.OnMain(ctx, func() { p.observer, failed = observe(p.events) }) == nil && failed == nil {
		p.caps = append(p.caps, CapSleep, CapLock)
	}
	go p.run(m)
	return p, nil
}

// observe registers for the notifications. Main thread only.
func observe(events chan Kind) (ns.ID, error) {
	hear := func(k Kind) func(*ns.Call) {
		return func(c *ns.Call) {
			observersMu.Lock()
			ch := observers[c.Self]
			observersMu.Unlock()
			select {
			case ch <- k: // a nil channel is never ready
			default:
			}
		}
	}
	if _, err := ns.NewClass("OnePlatformPowerObserver", "NSObject", nil, []ns.Method{
		{Sel: "willSleep:", Types: "v@:@", Do: hear(Suspending)},
		{Sel: "didWake:", Types: "v@:@", Do: hear(Resumed)},
		{Sel: "locked:", Types: "v@:@", Do: hear(ScreenLocked)},
		{Sel: "unlocked:", Types: "v@:@", Do: hear(ScreenUnlocked)},
	}); err != nil {
		return 0, err
	}
	o := ns.New("OnePlatformPowerObserver")
	workspace := ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter")
	session := ns.Send(ns.Class("NSDistributedNotificationCenter"), "defaultCenter")
	if o == 0 || workspace == 0 || session == 0 {
		return 0, ErrUnavailable
	}
	observersMu.Lock()
	observers[o] = events
	observersMu.Unlock()
	add := func(center ns.ID, selector string, name ns.ID) {
		ns.Send(center, "addObserver:selector:name:object:", o, ns.Sel(selector), name, 0)
	}
	add(workspace, "willSleep:", ns.Constant("NSWorkspaceWillSleepNotification"))
	add(workspace, "didWake:", ns.Constant("NSWorkspaceDidWakeNotification"))
	add(session, "locked:", ns.String("com.apple.screenIsLocked"))
	add(session, "unlocked:", ns.String("com.apple.screenIsUnlocked"))
	return o, nil
}

// run reports what the observer hears and asks for the power source.
func (p *macPower) run(m *Monitor) {
	t := time.NewTicker(sourcePoll)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case k := <-p.events:
			m.Report(Event{Kind: k})
		case <-t.C:
			if s := powerSource(); s != SourceUnknown {
				m.Report(Event{Kind: SourceChanged, Source: s})
			}
		}
	}
}

// powerSource asks what powers the machine now.
func powerSource() (s Source) {
	ns.Pool(func() {
		info := ns.Func("IOPSCopyPowerSourcesInfo", nil)
		if info == 0 {
			return
		}
		defer ns.CFRelease(info)
		switch v, _ := ns.GoString(ns.Func("IOPSGetProvidingPowerSourceType", []uintptr{info}), 64); v {
		case "AC Power": // kIOPMACPowerKey
			s = Mains
		case "Battery Power", "UPS Power":
			s = Battery
		}
	})
	return s
}

func (p *macPower) capabilities() []Capability { return append([]Capability(nil), p.caps...) }

func (p *macPower) idle(_ context.Context, threshold time.Duration) (bool, error) {
	// kCGEventSourceStateCombinedSessionState, kCGAnyInputEventType.
	seconds := ns.Floats("CGEventSourceSecondsSinceLastEventType", []uintptr{0, 0xffffffff})[0]
	return seconds >= threshold.Seconds(), nil
}

func (p *macPower) idleTime(context.Context) (time.Duration, error) {
	// kCGEventSourceStateCombinedSessionState, kCGAnyInputEventType.
	seconds := ns.Floats("CGEventSourceSecondsSinceLastEventType", []uintptr{0, 0xffffffff})[0]
	return time.Duration(seconds * float64(time.Second)), nil
}

func (p *macPower) inhibit(_ context.Context, h Hold, reason string) (func() error, error) {
	// A display that stays on keeps the machine from idle sleep as well.
	kind := "PreventUserIdleSystemSleep"
	if h == Display {
		kind = "PreventUserIdleDisplaySleep"
	}
	if r := []rune(reason); len(r) > maxAssertionName {
		reason = string(r[:maxAssertionName])
	}
	out := make([]byte, 4) // IOPMAssertionID *
	var status int32
	ns.Pool(func() {
		ns.Buffer(out, func(id uintptr) {
			status = -1
			if ns.Symbol("IOPMAssertionCreateWithName") != 0 {
				status = int32(ns.Func("IOPMAssertionCreateWithName", []uintptr{ns.String(kind), assertionLevelOn, ns.String(reason), id}))
			}
		})
	})
	if status != 0 {
		return nil, fmt.Errorf("%w: IOKit refused the power assertion (IOReturn %#x)", ErrUnavailable, uint32(status))
	}
	id := uintptr(binary.LittleEndian.Uint32(out))
	return sync.OnceValue(func() error {
		if status := int32(ns.Func("IOPMAssertionRelease", []uintptr{id})); status != 0 {
			return fmt.Errorf("power: releasing the assertion: IOReturn %#x", uint32(status))
		}
		return nil
	}), nil
}

// percent reads the internal battery's charge.
func (p *macPower) percent(context.Context) (percent int, ok bool) {
	ns.Pool(func() {
		info := ns.Func("IOPSCopyPowerSourcesInfo", nil)
		if info == 0 {
			return
		}
		defer ns.CFRelease(info)
		list := ns.Func("IOPSCopyPowerSourcesList", []uintptr{info})
		if list == 0 {
			return
		}
		defer ns.CFRelease(list)
		for i := range min(ns.Send(list, "count"), maxSources) {
			source := ns.Send(list, "objectAtIndex:", i)
			// The description belongs to info.
			d := ns.Func("IOPSGetPowerSourceDescription", []uintptr{info, source})
			value := func(key string) ns.ID { return ns.Send(d, "objectForKey:", ns.String(key)) }
			if kind, _ := ns.GoString(value("Type"), 64); kind != "InternalBattery" {
				continue
			}
			now := int(ns.Send(value("Current Capacity"), "integerValue"))
			full := int(ns.Send(value("Max Capacity"), "integerValue"))
			if full > 0 && now >= 0 && now <= full {
				percent, ok = int((int64(now)*100+int64(full)/2)/int64(full)), true
			}
			return
		}
	})
	return percent, ok
}

func (p *macPower) close() error {
	p.once.Do(func() {
		close(p.stop)
		if p.observer == 0 {
			return
		}
		observersMu.Lock()
		delete(observers, p.observer)
		observersMu.Unlock()
		// The centers hold the observer weakly; taking it off them needs the
		// main thread, and without it the observer just stays, unheard.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = macwin.OnMain(ctx, func() {
			for _, center := range []ns.ID{
				ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter"),
				ns.Send(ns.Class("NSDistributedNotificationCenter"), "defaultCenter"),
			} {
				ns.Send(center, "removeObserver:", p.observer)
			}
			ns.Release(p.observer)
		})
	})
	return nil
}
