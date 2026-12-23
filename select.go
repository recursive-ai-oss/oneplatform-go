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
	bc := backend.Config{DisplayName: cfg.displayName, Getenv: cfg.env, Accessory: cfg.accessory, Sink: sink,
		StickDeadZone: float32(cfg.deadZones.Stick), TriggerDeadZone: float32(cfg.deadZones.Trigger),
		HeadlessMenus: cfg.headlessMenus}
	kind := backend.Kind(cfg.backend)
	if name := bc.Getenv("ONEPLATFORM_BACKEND"); kind == backend.Auto && name != "" {
		k, err := backendNamed(name)
		if err != nil {
			return nil, err
		}
		kind = k
	}
	if kind == backend.Auto {
		kind = autoKind(bc)
	}
	f, ok := backend.Lookup(kind)
	if !ok {
		return nil, fmt.Errorf("%w: %s on %s", ErrBackendUnavailable, kind, runtime.GOOS)
	}
	return f(bc)
}

// backendNamed reads the ONEPLATFORM_BACKEND variable, which chooses the
// backend for a program that did not: "auto" or a backend's name, in any case.
func backendNamed(name string) (backend.Kind, error) {
	var names []string
	for _, k := range []backend.Kind{backend.Auto, backend.Headless, backend.Wayland, backend.X11, backend.Win32, backend.Cocoa, backend.Browser} {
		if strings.EqualFold(name, k.String()) {
			return k, nil
		}
		names = append(names, k.String())
	}
	return 0, fmt.Errorf("%w: ONEPLATFORM_BACKEND=%q; the names are %s", ErrBackendUnavailable, name, strings.Join(names, ", "))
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
