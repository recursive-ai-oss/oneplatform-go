package oneplatform

import (
	"fmt"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// ProgressState is how a window's progress shows on the taskbar or Dock.
type ProgressState = backend.ProgressState

// Progress states.
const (
	// ProgressNone shows no progress. It is the zero value.
	ProgressNone = backend.ProgressNone
	// ProgressIndeterminate shows activity of unknown length.
	ProgressIndeterminate = backend.ProgressIndeterminate
	// ProgressNormal shows how far the work has got.
	ProgressNormal = backend.ProgressNormal
	// ProgressError marks work that failed.
	ProgressError = backend.ProgressError
	// ProgressPaused marks work that is waiting.
	ProgressPaused = backend.ProgressPaused
)

// SetBadgeCount shows n as a badge on the application's icon; 0 removes it.
//
// macOS has it: the badge is on the Dock tile, which belongs to the
// application, so the last window to set it wins. Elsewhere the error matches
// [ErrUnsupported]. A negative n is an error. On macOS call it on the main
// thread.
func (w *Window) SetBadgeCount(n int) error {
	if n < 0 {
		return fmt.Errorf("oneplatform: badge count %d is negative", n)
	}
	if s, ok := w.impl.(backend.TaskbarSetter); ok {
		return s.SetBadgeCount(n)
	}
	return ErrUnsupported
}

// SetTaskbarProgress shows progress on the application's icon. value runs
// from 0 to 1 and is not used by [ProgressNone] and [ProgressIndeterminate].
//
// macOS has it, as a bar on the Dock tile with no separate look for
// [ProgressError] and [ProgressPaused]; the last window to set it wins.
// Elsewhere the error matches [ErrUnsupported]. On macOS call it on the main
// thread.
func (w *Window) SetTaskbarProgress(state ProgressState, value float64) error {
	if state > ProgressPaused || !(value >= 0 && value <= 1) {
		return fmt.Errorf("oneplatform: progress state %d with value %v is out of range", state, value)
	}
	if s, ok := w.impl.(backend.TaskbarSetter); ok {
		return s.SetProgress(state, value)
	}
	return ErrUnsupported
}
