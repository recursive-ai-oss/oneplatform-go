package oneplatform

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// openBackend starts the backend the options ask for. On Linux the automatic
// choice is Wayland when WAYLAND_DISPLAY names a socket that exists, X11
// otherwise, headless when neither is set; an explicit backend never falls back.
func openBackend(cfg appConfig, sink func(event.Event)) (backend.Backend, error) {
	bc := backend.Config{DisplayName: cfg.displayName, Getenv: Getenv, ServerDecorations: cfg.serverDecorations, Accessory: cfg.accessory, Sink: sink,
		StickDeadZone: cfg.stickDeadZone, TriggerDeadZone: cfg.triggerDeadZone}
	kind := cfg.backend
	if kind == backend.Auto {
		kind = autoKind(bc)
	}
	f, ok := backend.Lookup(kind)
	if !ok {
		return nil, fmt.Errorf("%w: %s on %s", ErrBackendUnavailable, kind, runtime.GOOS)
	}
	return f(bc)
}

func autoKind(bc backend.Config) backend.Kind {
	switch runtime.GOOS {
	case "linux":
		// An explicit display name says which server it names: an X display
		// has a colon (":1", "host:0"), a Wayland socket does not.
		if bc.DisplayName != "" {
			if strings.Contains(bc.DisplayName, ":") {
				return backend.X11
			}
			return backend.Wayland
		}
		if waylandUsable(bc) {
			if _, ok := backend.Lookup(backend.Wayland); ok {
				return backend.Wayland
			}
		}
		if bc.Getenv("DISPLAY") != "" {
			return backend.X11
		}
		return backend.Headless
	case "windows":
		return backend.Win32
	case "darwin":
		return backend.Cocoa
	case "js":
		return backend.Browser
	}
	return backend.Headless
}

// waylandUsable reports whether WAYLAND_DISPLAY names a socket that exists.
func waylandUsable(bc backend.Config) bool {
	name := bc.DisplayName
	if name == "" {
		name = bc.Getenv("WAYLAND_DISPLAY")
	}
	if name == "" {
		return false
	}
	if !filepath.IsAbs(name) {
		dir := bc.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return false
		}
		name = filepath.Join(dir, name)
	}
	_, err := os.Stat(name)
	return err == nil
}
