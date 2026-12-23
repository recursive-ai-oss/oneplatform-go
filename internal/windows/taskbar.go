//go:build windows

package windows

import (
	"fmt"
	"strconv"

	"recursiveai.org/go/oneplatform/internal/backend"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// TBPF_ flags of ITaskbarList3::SetProgressState, by backend.ProgressState.
var progressFlags = map[backend.ProgressState]uint32{
	backend.ProgressNone: 0, backend.ProgressIndeterminate: 1, backend.ProgressNormal: 2,
	backend.ProgressError: 4, backend.ProgressPaused: 8,
}

// taskbarStatus is what a window's taskbar button should show. It is kept to be
// sent again when the shell makes the button, which may be after the first call
// and happens again when Explorer restarts.
type taskbarStatus struct {
	set      bool
	badge    int
	state    backend.ProgressState
	fraction float64
}

// SetBadgeCount shows n on the taskbar button as an overlay icon.
func (w *win) SetBadgeCount(n int) error {
	return w.changeTaskbar(func(t *taskbarStatus) { t.badge = n })
}

// SetProgress shows progress on the taskbar button.
func (w *win) SetProgress(state backend.ProgressState, fraction float64) error {
	return w.changeTaskbar(func(t *taskbarStatus) { t.state, t.fraction = state, fraction })
}

func (w *win) changeTaskbar(change func(*taskbarStatus)) (err error) {
	if !w.b.do(func() {
		if w.closed {
			err = backend.ErrClosed
			return
		}
		if !w.taskbar.set {
			w32.AllowMessage(w.hwnd, w.b.buttonCreated)
		}
		next := w.taskbar
		next.set = true
		change(&next)
		if err = w.showTaskbar(next); err == nil {
			w.taskbar = next
		}
	}) {
		return backend.ErrClosed
	}
	return err
}

// showTaskbar sends a status to the shell. Called on the loop thread.
func (w *win) showTaskbar(t taskbarStatus) error {
	b := w.b
	if b.taskbarList == 0 {
		if !w32.OleInitialize() {
			return fmt.Errorf("%w: no COM apartment for the taskbar", backend.ErrUnsupported)
		}
		list, hr := w32.NewTaskbarList()
		if hr.Failed() {
			return fmt.Errorf("%w: no taskbar (HRESULT %#x)", backend.ErrUnsupported, uint32(hr))
		}
		b.taskbarList = list
	}
	failed := func(what string, hr w32.HRESULT) error {
		return fmt.Errorf("windows: taskbar %s: HRESULT %#x", what, uint32(hr))
	}
	if hr := w32.TaskbarSetProgressState(b.taskbarList, w.hwnd, progressFlags[t.state]); hr.Failed() {
		return failed("progress state", hr)
	}
	// A value would turn no progress or an unknown amount into a normal bar.
	if t.state != backend.ProgressNone && t.state != backend.ProgressIndeterminate {
		if hr := w32.TaskbarSetProgressValue(b.taskbarList, w.hwnd, uint32(t.fraction*10000+0.5), 10000); hr.Failed() {
			return failed("progress value", hr)
		}
	}
	var icon uintptr
	var text string
	if t.badge > 0 {
		size := max(16, min(64, int(16*w.scale+0.5)))
		i, err := w32.CreateIcon(size, size, badgePixels(t.badge, size))
		if err != nil {
			return err
		}
		defer w32.DestroyIcon(i)
		icon, text = i, strconv.Itoa(t.badge)
	}
	if hr := w32.TaskbarSetOverlayIcon(b.taskbarList, w.hwnd, icon, text); hr.Failed() {
		return failed("overlay icon", hr)
	}
	return nil
}
