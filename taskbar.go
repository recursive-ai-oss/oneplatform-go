package oneplatform

import (
	"fmt"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// ProgressState is how a window's progress shows on the taskbar or Dock.
type ProgressState uint8

// Progress states.
const (
	// ProgressNone shows no progress. It is the zero value.
	ProgressNone ProgressState = iota
	// ProgressIndeterminate shows activity of unknown length.
	ProgressIndeterminate
	// ProgressNormal shows how far the work has got.
	ProgressNormal
	// ProgressError marks work that failed.
	ProgressError
	// ProgressPaused marks work that is waiting.
	ProgressPaused
)

var progressStateNames = [...]string{"none", "indeterminate", "normal", "error", "paused"}

// String returns the state's name in lower case.
func (s ProgressState) String() string {
	if int(s) < len(progressStateNames) {
		return progressStateNames[s]
	}
	return fmt.Sprintf("ProgressState(%d)", uint8(s))
}

// The constants are converted to the backends' by number.
var _ = [1]struct{}{}[int(ProgressPaused)-int(backend.ProgressPaused)]

// SetBadgeCount shows n as a badge on the application's icon; 0 removes it.
//
// Windows draws it over the window's taskbar button ("9+" above 9). macOS has it
// on the Dock tile, which belongs to the application, so the last window to set
// it wins. Linux sends the launcher
// entry signal for the window's application ID (docks that listen show it; the
// others ignore it). Elsewhere the error matches [ErrUnsupported]. A negative n
// is an error. On macOS call it on the main thread.
func (w *Window) SetBadgeCount(n int) error {
	if n < 0 {
		return fmt.Errorf("oneplatform: badge count %d is negative", n)
	}
	old := w.badge
	w.badge = n
	var err error
	if s, ok := w.impl.(backend.TaskbarSetter); ok {
		err = s.SetBadgeCount(n)
	} else {
		err = w.updateLauncher()
	}
	if err != nil {
		w.badge = old
	}
	return err
}

// BadgeCount returns the badge last shown.
func (w *Window) BadgeCount() int { return w.badge }

// SetTaskbarProgress shows progress on the application's icon. value runs
// from 0 to 1 and is not used by [ProgressNone] and [ProgressIndeterminate].
//
// Windows fills the window's taskbar button, red for [ProgressError] and yellow
// for [ProgressPaused]. macOS has it as a bar on the Dock tile with no separate
// look for those two; the last window to set it wins. Linux
// sends the launcher entry signal, which has one look for every state.
// Elsewhere the error matches [ErrUnsupported]. On macOS call it on the main
// thread.
func (w *Window) SetTaskbarProgress(state ProgressState, value float64) error {
	if state > ProgressPaused || !(value >= 0 && value <= 1) {
		return fmt.Errorf("oneplatform: progress state %d with value %v is out of range", state, value)
	}
	oldState, oldValue := w.progressState, w.progress
	w.progressState, w.progress = state, value
	if state == ProgressNone {
		w.progress = 0
	}
	var err error
	if s, ok := w.impl.(backend.TaskbarSetter); ok {
		err = s.SetProgress(backend.ProgressState(state), value)
	} else {
		err = w.updateLauncher()
	}
	if err != nil {
		w.progressState, w.progress = oldState, oldValue
	}
	return err
}

// TaskbarProgress returns the progress last shown.
func (w *Window) TaskbarProgress() (ProgressState, float64) { return w.progressState, w.progress }

// CanShowTaskbarStatus reports whether the badge and progress calls work. On
// Linux it says only that there is a session bus to send on.
func (w *Window) CanShowTaskbarStatus() bool {
	if _, ok := w.impl.(backend.TaskbarSetter); ok {
		return true
	}
	return w.launcherReady()
}
