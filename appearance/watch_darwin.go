//go:build darwin && !ios && (amd64 || arm64)

package appearance

// macOS: the application's effectiveAppearance (the AppleInterfaceStyle
// default before there is an application object), NSColor.controlAccentColor
// and the accessibility display options of NSWorkspace. There is no system
// text size and no forced colours, and a Mac always has a fine pointer.

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"strings"
	"sync"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmain"
)

// settleDelay is how long after a change the values are read again: AppKit
// may say that they changed before it answers with the new ones.
const settleDelay = 500 * time.Millisecond

// Watcher follows the desktop's preferences until it is closed. Its methods
// may be called from any goroutine.
type Watcher struct {
	mu       sync.Mutex
	cur      Settings
	observer ns.ID
	read     func() Settings // main thread only
	changed  chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
	once     sync.Once
}

// The open watchers by their observer object.
var (
	watchersMu sync.Mutex
	watchers   = map[ns.ID]*Watcher{}
)

// Watch reads the preferences and calls onChange with the new values after
// each change. onChange runs on a goroutine of the watcher, one call at a
// time. The reading is done on the main thread and changes arrive while its
// run loop turns: call Watch there, or from another goroutine while an App
// pumps. It returns an error matching [ErrUnsupported] when the main thread
// did not answer before ctx ended.
func Watch(ctx context.Context, onChange func(Settings)) (*Watcher, error) {
	return watch(ctx, onChange, systemSettings)
}

func watch(ctx context.Context, onChange func(Settings), read func() Settings) (*Watcher, error) {
	w := &Watcher{read: read, changed: make(chan struct{}, 1)}
	var failed error
	if err := macmain.OnMain(ctx, func() {
		if failed = w.observe(); failed == nil {
			w.cur = read()
		}
	}); err != nil {
		failed = err
	}
	if failed != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, failed)
	}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	go w.run(onChange, w.cur)
	return w, nil
}

// observe registers for the notifications of a change. Main thread only.
func (w *Watcher) observe() error {
	_, err := ns.NewClass("OnePlatformAppearanceObserver", "NSObject", nil, []ns.Method{
		{Sel: "changed:", Types: "v@:@", Do: func(c *ns.Call) {
			watchersMu.Lock()
			w := watchers[c.Self]
			watchersMu.Unlock()
			if w == nil {
				return
			}
			w.reread()
			time.AfterFunc(settleDelay, func() {
				_ = macmain.OnMain(w.ctx, w.reread)
			})
		}},
	})
	if err != nil {
		return err
	}
	o := ns.New("OnePlatformAppearanceObserver")
	if o == 0 {
		return fmt.Errorf("no observer")
	}
	w.observer = o
	watchersMu.Lock()
	watchers[o] = w
	watchersMu.Unlock()
	add := func(center, name ns.ID) {
		ns.Send(center, "addObserver:selector:name:object:", o, ns.Sel("changed:"), name, 0)
	}
	workspace, distributed, local := centers()
	add(workspace, ns.Constant("NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification"))
	add(distributed, ns.String("AppleInterfaceThemeChangedNotification"))
	add(distributed, ns.String("AppleColorPreferencesChangedNotification"))
	add(local, ns.Constant("NSSystemColorsDidChangeNotification"))
	return nil
}

func centers() (workspace, distributed, local ns.ID) {
	return ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "notificationCenter"),
		ns.Send(ns.Class("NSDistributedNotificationCenter"), "defaultCenter"),
		ns.Send(ns.Class("NSNotificationCenter"), "defaultCenter")
}

// reread takes in what the system says now. Main thread only.
func (w *Watcher) reread() {
	if w.ctx != nil && w.ctx.Err() != nil {
		return
	}
	s := w.read()
	w.mu.Lock()
	differs := s != w.cur
	w.cur = s
	w.mu.Unlock()
	if differs {
		select {
		case w.changed <- struct{}{}:
		default:
		}
	}
}

func (w *Watcher) run(onChange func(Settings), told Settings) {
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.changed:
		}
		if s := w.Settings(); s != told {
			told = s
			if onChange != nil {
				onChange(s)
			}
		}
	}
}

// systemSettings reads the preferences. Main thread only.
func systemSettings() (s Settings) {
	text := func(id ns.ID) string {
		v, _ := ns.GoString(id, 256)
		return v
	}
	s.Scheme, s.HasMouse = SchemeLight, true
	style := ""
	if app := ns.Constant("NSApp"); app != 0 {
		style = text(ns.Send(ns.Send(app, "effectiveAppearance"), "name"))
	} else {
		defaults := ns.Send(ns.Class("NSUserDefaults"), "standardUserDefaults")
		style = text(ns.Send(defaults, "stringForKey:", ns.String("AppleInterfaceStyle")))
	}
	if strings.Contains(style, "Dark") {
		s.Scheme = SchemeDark
	}
	workspace := ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace")
	s.HighContrast = ns.Bool(workspace, "accessibilityDisplayShouldIncreaseContrast")
	s.ReducedTransparency = ns.Bool(workspace, "accessibilityDisplayShouldReduceTransparency")
	s.ReducedMotion = ns.Bool(workspace, "accessibilityDisplayShouldReduceMotion")
	colour := ns.Send(ns.Send(ns.Class("NSColor"), "controlAccentColor"), "colorUsingColorSpace:",
		ns.Send(ns.Class("NSColorSpace"), "sRGBColorSpace"))
	if colour != 0 {
		part := func(name string) uint8 {
			return uint8(math.Round(min(max(ns.Float(colour, name), 0), 1) * 255))
		}
		s.Accent = color.RGBA{part("redComponent"), part("greenComponent"), part("blueComponent"), 255}
		s.HasAccent = true
	}
	return s
}

// Settings returns the preferences as last read.
func (w *Watcher) Settings() Settings {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cur
}

// Close stops watching. It is safe to call more than once.
func (w *Watcher) Close() error {
	w.once.Do(func() {
		w.cancel()
		watchersMu.Lock()
		delete(watchers, w.observer)
		watchersMu.Unlock()
		// The centres hold the observer weakly; taking it off them needs the
		// main thread, and without it the observer just stays, unheard.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = macmain.OnMain(ctx, func() {
			workspace, distributed, local := centers()
			for _, center := range []ns.ID{workspace, distributed, local} {
				ns.Send(center, "removeObserver:", w.observer)
			}
			ns.Release(w.observer)
		})
	})
	return nil
}
