package oneplatform

import (
	"context"
	"runtime"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/appearance"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// AppearanceSource says where [App.Appearance] comes from.
type AppearanceSource struct {
	// Name says where the values come from.
	Name string
	// Live is true when the values follow the system.
	Live bool
	// Reason says why they do not.
	Reason string
}

type appearanceState struct {
	mu       sync.Mutex
	started  bool
	system   appearance.Settings
	override *appearance.Settings
	source   AppearanceSource
	watcher  interface{ Close() error }
	cancel   context.CancelFunc
	done     chan struct{}
}

func (s *appearanceState) effective() appearance.Settings {
	if s.override != nil {
		return *s.override
	}
	return s.system
}

func (s *appearanceState) stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watcher != nil {
		_ = s.watcher.Close()
		s.watcher = nil
	}
}

// Appearance returns how the user set up the system: dark or light, motion,
// contrast, text size and pointing devices. The first call starts watching.
// Windows and a browser answer at once. A Linux desktop is asked without
// blocking: the first call returns the defaults, and the desktop's answer
// arrives as [event.AppearanceChanged]. The headless backend never reads the
// machine it runs on.
func (a *App) Appearance() appearance.Settings {
	a.watchAppearance()
	a.look.mu.Lock()
	defer a.look.mu.Unlock()
	return a.look.effective()
}

// AppearanceSource reports whether [App.Appearance] follows the system. Until
// the desktop has answered it is not live.
func (a *App) AppearanceSource() AppearanceSource {
	a.watchAppearance()
	a.look.mu.Lock()
	defer a.look.mu.Unlock()
	return a.look.source
}

// OverrideAppearance replaces what the system says until called with nil, so a
// test or tool can see the program in another appearance. A change of the
// effective values queues [event.AppearanceChanged].
func (a *App) OverrideAppearance(s *appearance.Settings) {
	a.look.mu.Lock()
	before := a.look.effective()
	a.look.override = nil
	if s != nil {
		c := *s
		a.look.override = &c
	}
	changed := a.look.effective() != before
	a.look.mu.Unlock()
	if changed {
		a.deliver(event.AppearanceChanged{})
	}
}

func (a *App) watchAppearance() {
	s := &a.look
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || a.closed {
		return
	}
	s.started = true
	switch a.be.Kind() {
	case backend.Headless:
		s.source = AppearanceSource{Name: "defaults", Reason: "the headless backend reads no desktop settings"}
		return
	}
	if w, ok := a.be.(backend.AppearanceWatcher); ok {
		// Read at once. The backend calls from its own thread, which must not
		// wait for s.mu while the caller holds it and waits for the backend.
		now, source := w.WatchAppearance(func(v appearance.Settings) {
			a.Post(func() { a.systemAppearance(v) })
		})
		s.system, s.source = now, AppearanceSource{Name: source, Live: true}
		return
	}
	s.source = AppearanceSource{Name: "defaults", Reason: "the desktop has not answered yet"}
	if a.be.Kind() == backend.Browser {
		a.watchPage()
		return
	}
	// The pointing devices are known without the desktop's answer.
	s.system = localLook()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	s.cancel, s.done = cancel, make(chan struct{})
	done := s.done
	changed := func(v appearance.Settings) {
		s.mu.Lock()
		before := s.effective()
		s.system = v
		diff := s.effective() != before
		s.mu.Unlock()
		if diff {
			a.Post(func() { a.deliver(event.AppearanceChanged{}) })
		}
	}
	go func() {
		defer close(done)
		defer cancel()
		w, err := appearance.Watch(ctx, changed)
		if err != nil {
			s.mu.Lock()
			s.source.Reason = err.Error()
			s.mu.Unlock()
			return
		}
		s.mu.Lock()
		name := "XDG desktop portal"
		if runtime.GOOS == "darwin" {
			name = "AppKit"
		}
		s.watcher, s.source = w, AppearanceSource{Name: name, Live: true}
		s.mu.Unlock()
		changed(w.Settings())
	}()
}

// systemAppearance records what the system now says.
func (a *App) systemAppearance(v appearance.Settings) {
	s := &a.look
	s.mu.Lock()
	before := s.effective()
	s.system = v
	changed := s.effective() != before
	s.mu.Unlock()
	if changed {
		a.deliver(event.AppearanceChanged{})
	}
}

// watchPage reads the page's preferences, which are there at once, so the
// first [App.Appearance] already holds them. The caller holds a.look.mu.
func (a *App) watchPage() {
	s := &a.look
	w, err := appearance.Watch(context.Background(), func(v appearance.Settings) {
		s.mu.Lock()
		before := s.effective()
		s.system = v
		diff := s.effective() != before
		s.mu.Unlock()
		if diff {
			a.Post(func() { a.deliver(event.AppearanceChanged{}) })
		}
	})
	if err != nil {
		s.source.Reason = err.Error()
		return
	}
	done := make(chan struct{})
	close(done)
	s.cancel, s.done = func() {}, done
	s.watcher, s.system = w, w.Settings()
	s.source = AppearanceSource{Name: "CSS media queries", Live: true}
}
