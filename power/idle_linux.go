//go:build linux

package power

// Who knows how long the user has been away: the compositor through
// ext-idle-notify-v1 on Wayland, the MIT-SCREEN-SAVER extension on X11.

import (
	"context"
	"math"
	"os"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// idleSource answers for one display server connection. Calls are serialised
// by the owner.
type idleSource interface {
	idle(ctx context.Context, threshold time.Duration) (bool, error)
	close()
}

// openIdle returns the window system's idle source, or nil.
func openIdle(ctx context.Context) idleSource {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		// XWayland only sees its own clients' input, so there is no falling
		// back to X11 here.
		if w := openWaylandIdle(ctx); w != nil {
			return w
		}
		return nil
	}
	if display := os.Getenv("DISPLAY"); display != "" {
		c, err := x11.Dial(ctx, display)
		if err != nil {
			return nil
		}
		s, err := x11.InitScreenSaver(ctx, c)
		if err != nil || len(c.Setup().Screens) == 0 {
			c.Close()
			return nil
		}
		return &x11Idle{c: c, s: s}
	}
	return nil
}

type x11Idle struct {
	c *x11.Conn
	s *x11.ScreenSaver
}

func (x *x11Idle) idle(ctx context.Context, threshold time.Duration) (bool, error) {
	away, err := x.s.IdleTime(ctx, x.c.Setup().Screens[0].Root.Drawable())
	return err == nil && away >= threshold, err
}

func (x *x11Idle) idleTime(ctx context.Context) (time.Duration, error) {
	return x.s.IdleTime(ctx, x.c.Setup().Screens[0].Root.Drawable())
}

func (x *x11Idle) close() { x.c.Close() }

type waylandIdle struct {
	c         *wayland.Conn
	notifier  *wayland.ExtIdleNotifierV1
	seat      *wayland.Seat
	note      *wayland.ExtIdleNotificationV1
	threshold time.Duration
	away      bool
}

func openWaylandIdle(ctx context.Context) *waylandIdle {
	c, err := wayland.Connect(ctx)
	if err != nil {
		return nil
	}
	reg, globals, err := c.Registry(ctx)
	if err == nil {
		ng, ok1 := wayland.Find(globals, "ext_idle_notifier_v1")
		sg, ok2 := wayland.Find(globals, "wl_seat")
		if ok1 && ok2 {
			n, err1 := wayland.Bind[wayland.ExtIdleNotifierV1](reg, ng, 1)
			s, err2 := wayland.Bind[wayland.Seat](reg, sg, 1)
			if err1 == nil && err2 == nil {
				return &waylandIdle{c: c, notifier: n, seat: s}
			}
		}
	}
	c.Close()
	return nil
}

func (w *waylandIdle) idle(ctx context.Context, threshold time.Duration) (bool, error) {
	if threshold != w.threshold {
		if w.note != nil {
			w.note.Destroy()
		}
		w.threshold, w.away = threshold, false
		note := w.notifier.GetIdleNotification(uint32(min(threshold.Milliseconds(), math.MaxUint32)), w.seat)
		note.OnIdled(func() { w.away = true })
		note.OnResumed(func() { w.away = false })
		w.note = note
	}
	// The roundtrip reads whatever the compositor has said since last time.
	if err := w.c.Roundtrip(ctx); err != nil {
		return false, err
	}
	return w.away, nil
}

func (w *waylandIdle) close() { w.c.Close() }
