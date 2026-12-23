//go:build (!linux && !js && !(darwin && !ios && (amd64 || arm64))) || android

package appearance

import "context"

// Watcher follows the desktop's preferences until it is closed. Its methods
// may be called from any goroutine.
type Watcher struct{}

// Watch returns an error matching [ErrUnsupported] on this system.
func Watch(ctx context.Context, onChange func(Settings)) (*Watcher, error) {
	return nil, ErrUnsupported
}

// Settings returns the zero value on this system.
func (w *Watcher) Settings() Settings { return Settings{} }

// Close does nothing on this system.
func (w *Watcher) Close() error { return nil }
