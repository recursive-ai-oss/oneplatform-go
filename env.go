package oneplatform

import (
	"os"
	"runtime"
	"sync"
)

var (
	envMu  sync.Mutex
	envSet = map[string]*string{}
)

// SetEnv overrides an environment variable for this package's own lookups
// (DISPLAY, WAYLAND_DISPLAY, XDG_RUNTIME_DIR and the like) without changing
// the process environment, which is shared with other goroutines. A nil value
// hides the variable. It affects apps created afterwards.
func SetEnv(name string, value *string) {
	envMu.Lock()
	defer envMu.Unlock()
	envSet[name] = value
}

// Getenv reads an environment variable the way the backends do: overrides
// from [SetEnv] first, then the process environment.
func Getenv(name string) string {
	envMu.Lock()
	v, ok := envSet[name]
	envMu.Unlock()
	if ok {
		if v == nil {
			return ""
		}
		return *v
	}
	return os.Getenv(name)
}

// RunningOn describes the kind of device the program runs on.
type RunningOn struct {
	// Desktop is true on Linux, Windows and macOS.
	Desktop bool
	// Mobile is true on Android and iOS; Phone is a mobile device with a phone-sized screen.
	Mobile, Phone bool
	// Android and IOS name the mobile system.
	Android, IOS bool
	// Browser is true in a web page.
	Browser bool
}

// Running reports what the program runs on, from the build target.
func Running() RunningOn {
	switch runtime.GOOS {
	case "js":
		return RunningOn{Browser: true}
	case "android":
		return RunningOn{Mobile: true, Android: true, Phone: true}
	case "ios":
		return RunningOn{Mobile: true, IOS: true, Phone: true}
	}
	return RunningOn{Desktop: true}
}
