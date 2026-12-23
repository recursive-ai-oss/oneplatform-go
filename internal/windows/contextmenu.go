//go:build windows

package windows

import (
	"math"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
	"recursiveai.org/go/oneplatform/internal/winmenu"
	"recursiveai.org/go/oneplatform/menu"
)

var (
	_ backend.ContextMenuer = (*win)(nil)
	_ backend.WindowMenuer  = (*win)(nil)
)

// contextMenu is the state of the open popup, used on the loop thread.
type contextMenu struct {
	ended  bool
	chosen string
}

func (w *win) ContextMenuSupported() bool { return true }

func (w *win) WindowMenuSupported() bool { return true }

// ShowContextMenu tracks the popup on the loop thread, whose modal loop keeps
// dispatching the program's requests while the program's own loop runs on.
func (w *win) ShowContextMenu(items []menu.Item, x, y float32) error {
	if w.closed {
		return backend.ErrClosed
	}
	w.b.post(func() {
		if w.closed {
			w.b.emit(event.ContextMenuClosed{Target: event.Target{Window: w.id}})
			return
		}
		m := winmenu.Build(barItems(items), false, 1)
		defer m.Destroy()
		state := &contextMenu{}
		w.popupMenu = state
		p := w32.ClientToScreen(w.hwnd, w32.Point{
			X: int32(math.Round(float64(x) * w.scale)),
			Y: int32(math.Round(float64(y) * w.scale)),
		})
		// The owner must be in front for a click elsewhere to close the menu,
		// and the posted message ends the tracking cleanly (TrackPopupMenuEx,
		// remarks).
		w32.SetForegroundWindow(w.hwnd)
		cmd := w32.TrackPopupMenuEx(m.Handle, w32.TPM_RIGHTBUTTON|w32.TPM_RETURNCMD, p.X, p.Y, w.hwnd)
		w32.PostMessage(w.hwnd, w32.WM_NULL, 0, 0)
		w.popupMenu = nil
		id := state.chosen
		if !state.ended && cmd != 0 {
			id = m.Commands[cmd]
		}
		w.b.emit(event.ContextMenuClosed{Target: event.Target{Window: w.id}, ID: id})
	})
	return nil
}

// EndContextMenu runs inside the menu's modal loop: tasks are served in the
// order they were posted, so the menu is open by then.
func (w *win) EndContextMenu(id string) {
	w.b.post(func() {
		if m := w.popupMenu; m != nil && !m.ended {
			m.ended, m.chosen = true, id
			w32.EndMenu()
		}
	})
}
