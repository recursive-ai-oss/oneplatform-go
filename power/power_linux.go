//go:build linux

package power

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

// The services: org.freedesktop.login1 (PrepareForSleep, Lock, Unlock,
// IdleHint, Inhibit) and org.freedesktop.UPower (OnBattery) on the system bus,
// org.freedesktop.ScreenSaver (ActiveChanged, Inhibit, and the idle time where
// the window system cannot say) on the session bus.
const (
	loginName  = "org.freedesktop.login1"
	loginPath  = dbus.ObjectPath("/org/freedesktop/login1")
	manager    = "org.freedesktop.login1.Manager"
	session    = "org.freedesktop.login1.Session"
	upowerName = "org.freedesktop.UPower"
	upowerPath = dbus.ObjectPath("/org/freedesktop/UPower")
	saverName  = "org.freedesktop.ScreenSaver"
	saverPath  = dbus.ObjectPath("/org/freedesktop/ScreenSaver")
	properties = "org.freedesktop.DBus.Properties"
)

type linux struct {
	system, bus *dbus.Conn // either may be nil
	window      idleSource // nil where the window system cannot say
	idleMu      sync.Mutex
	caps        []Capability
	mu          sync.Mutex
}

func open(ctx context.Context, m *Monitor) (backend, error) {
	l := &linux{}
	l.system, _ = dbus.DialSystem(ctx)
	l.bus, _ = dbus.DialSession(ctx)
	l.window = openIdle(ctx)
	on := func(c *dbus.Conn, rule dbus.MatchRule, fn func(*dbus.Message)) bool {
		_, err := c.Subscribe(ctx, rule, fn)
		return err == nil
	}
	lock := func(locked bool) {
		k := ScreenUnlocked
		if locked {
			k = ScreenLocked
		}
		m.Report(Event{Kind: k})
	}
	source := func(onBattery bool) {
		s := Mains
		if onBattery {
			s = Battery
		}
		m.Report(Event{Kind: SourceChanged, Source: s})
	}
	var sleep, locks bool
	if c := l.system; c != nil && has(ctx, c, loginName) {
		sleep = on(c, dbus.MatchRule{Sender: loginName, Interface: manager, Member: "PrepareForSleep", Path: loginPath}, func(msg *dbus.Message) {
			var start bool
			if msg.Store(&start) == nil {
				k := Resumed
				if start {
					k = Suspending
				}
				m.Report(Event{Kind: k})
			}
		})
		if path, err := sessionPath(ctx, c); err == nil {
			a := on(c, dbus.MatchRule{Sender: loginName, Interface: session, Member: "Lock", Path: path}, func(*dbus.Message) { lock(true) })
			b := on(c, dbus.MatchRule{Sender: loginName, Interface: session, Member: "Unlock", Path: path}, func(*dbus.Message) { lock(false) })
			locks = a && b
		}
		l.caps = append(l.caps, CapInhibit)
	}
	if c := l.bus; c != nil && has(ctx, c, saverName) {
		if on(c, dbus.MatchRule{Sender: saverName, Interface: saverName, Member: "ActiveChanged"}, func(msg *dbus.Message) {
			var active bool
			if msg.Store(&active) == nil {
				lock(active)
			}
		}) {
			locks = true
		}
		// Without logind the screen saver can still hold the display awake.
		if !slices.Contains(l.caps, CapInhibit) {
			l.caps = append(l.caps, CapInhibit)
		}
	}
	// The window system alone can say, where no screen saver service does.
	if _, err := l.idle(ctx, time.Hour); err == nil {
		l.caps = append(l.caps, CapIdle)
	}
	if sleep {
		l.caps = append(l.caps, CapSleep)
	}
	if locks {
		l.caps = append(l.caps, CapLock)
	}
	if c := l.system; c != nil {
		var v dbus.Variant
		reply, err := c.Object(upowerName, upowerPath).Call(ctx, properties+".Get", upowerName, "OnBattery")
		if err == nil && reply.Store(&v) == nil {
			if b, ok := v.Value.(bool); ok {
				// The starting source is state, not a change.
				m.mu.Lock()
				m.source = Mains
				if b {
					m.source = Battery
				}
				m.mu.Unlock()
				if on(c, dbus.MatchRule{Sender: upowerName, Interface: properties, Member: "PropertiesChanged", Path: upowerPath}, func(msg *dbus.Message) {
					var iface string
					var changed map[string]dbus.Variant
					var gone []string
					if msg.Store(&iface, &changed, &gone) == nil {
						if b, ok := changed["OnBattery"].Value.(bool); ok {
							source(b)
						}
					}
				}) {
					l.caps = append(l.caps, CapSource)
				}
			}
		}
	}
	return l, nil
}

func has(ctx context.Context, c *dbus.Conn, name string) bool {
	ok, err := c.NameHasOwner(ctx, name)
	return err == nil && ok
}

func sessionPath(ctx context.Context, c *dbus.Conn) (dbus.ObjectPath, error) {
	id := os.Getenv("XDG_SESSION_ID")
	if id == "" {
		id = "auto"
	}
	reply, err := c.Object(loginName, loginPath).Call(ctx, manager+".GetSession", id)
	if err != nil {
		return "", err
	}
	var p dbus.ObjectPath
	return p, reply.Store(&p)
}

func (l *linux) capabilities() []Capability { return append([]Capability(nil), l.caps...) }

// idle asks the screen saver service for the time since the last input, in
// milliseconds.
func (l *linux) idle(ctx context.Context, threshold time.Duration) (bool, error) {
	l.idleMu.Lock()
	defer l.idleMu.Unlock()
	if l.window != nil {
		return l.window.idle(ctx, threshold)
	}
	if l.bus == nil {
		return false, ErrUnavailable
	}
	reply, err := l.bus.Object(saverName, saverPath).Call(ctx, saverName+".GetSessionIdleTime")
	if err != nil {
		return false, err
	}
	var ms uint32
	if err := reply.Store(&ms); err != nil {
		return false, err
	}
	return time.Duration(ms)*time.Millisecond >= threshold, nil
}

// idleTime asks the X server where there is one, else the screen saver
// service; a Wayland compositor only says when a threshold is crossed.
func (l *linux) idleTime(ctx context.Context) (time.Duration, error) {
	l.idleMu.Lock()
	defer l.idleMu.Unlock()
	if c, ok := l.window.(idleClock); ok {
		return c.idleTime(ctx)
	}
	if l.bus == nil {
		return 0, ErrUnavailable
	}
	reply, err := l.bus.Object(saverName, saverPath).Call(ctx, saverName+".GetSessionIdleTime")
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var ms uint32
	if err := reply.Store(&ms); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// inhibit takes logind's block locks, whose descriptors are the holds; for the
// display it asks the screen saver service first, which is what desktops heed.
func (l *linux) inhibit(ctx context.Context, h Hold, reason string) (func() error, error) {
	var releases []func() error
	release := func() error {
		var errs []error
		for _, r := range releases {
			errs = append(errs, r())
		}
		return errors.Join(errs...)
	}
	logind := func(what string) error {
		if l.system == nil {
			return ErrUnavailable
		}
		reply, err := l.system.Object(loginName, loginPath).Call(ctx, manager+".Inhibit", what, os.Args[0], reason, "block")
		if err != nil {
			return errors.Join(ErrUnavailable, err)
		}
		var fd dbus.UnixFD
		if err := reply.Store(&fd); err != nil || int(fd) >= len(reply.Files) {
			return errors.Join(ErrUnavailable, err)
		}
		releases = append(releases, reply.Files[fd].Close)
		return nil
	}
	if err := logind("sleep"); err != nil && h == Sleep {
		return nil, err
	}
	if h == Display {
		saver := false
		if l.bus != nil {
			var cookie uint32
			obj := l.bus.Object(saverName, saverPath)
			if reply, err := obj.Call(ctx, saverName+".Inhibit", os.Args[0], reason); err == nil && reply.Store(&cookie) == nil {
				saver = true
				releases = append(releases, func() error {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_, err := obj.Call(ctx, saverName+".UnInhibit", cookie)
					return err
				})
			}
		}
		if !saver {
			if err := logind("idle"); err != nil {
				_ = release()
				return nil, err
			}
		}
	}
	var once sync.Once
	return func() (err error) {
		once.Do(func() { err = release() })
		return err
	}, nil
}

// percent asks UPower's display device.
func (l *linux) percent(ctx context.Context) (int, bool) {
	if l.system == nil {
		return 0, false
	}
	get := func(name string) (any, bool) {
		var v dbus.Variant
		reply, err := l.system.Object(upowerName, upowerPath+"/devices/DisplayDevice").Call(ctx, properties+".Get", upowerName+".Device", name)
		if err != nil || reply.Store(&v) != nil {
			return nil, false
		}
		return v.Value, true
	}
	present, _ := get("IsPresent")
	if v, ok := present.(bool); !ok || !v {
		return 0, false
	}
	p, _ := get("Percentage")
	f, ok := p.(float64)
	if !ok || !(f >= 0 && f <= 100) {
		return 0, false
	}
	return int(f + 0.5), true
}

func (l *linux) close() error {
	l.idleMu.Lock()
	if l.window != nil {
		l.window.close()
		l.window = nil
	}
	l.idleMu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range []*dbus.Conn{l.system, l.bus} {
		if c != nil {
			c.Close()
		}
	}
	return nil
}
