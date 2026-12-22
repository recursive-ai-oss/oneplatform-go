//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"strconv"

	"recursiveai.org/go/oneplatform/internal/backend"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// The Dock tile is the application's: windows share it (NSDockTile).
func dockTile() ns.ID {
	return ns.Send(ns.Send(ns.Class("NSApplication"), "sharedApplication"), "dockTile")
}

func (w *win) dock(fn func(tile ns.ID)) error {
	if w.closed {
		return backend.ErrClosed
	}
	if !ns.IsMainThread() {
		return backend.ErrUnsupported
	}
	ns.Pool(func() {
		tile := dockTile()
		fn(tile)
		ns.Send(tile, "display")
	})
	return nil
}

// SetBadgeCount labels the Dock tile with n; 0 removes the label.
func (w *win) SetBadgeCount(n int) error {
	return w.dock(func(tile ns.ID) {
		var label ns.ID
		if n > 0 {
			label = ns.String(strconv.Itoa(n))
		}
		ns.Send(tile, "setBadgeLabel:", label)
	})
}

// SetProgress draws the application's icon with a progress bar over it as the
// Dock tile's content view, or returns the tile to the plain icon.
func (w *win) SetProgress(state backend.ProgressState, value float64) error {
	return w.dock(func(tile ns.ID) {
		if state == backend.ProgressNone {
			ns.Send(tile, "setContentView:", 0)
			return
		}
		size := ns.GetPoint(tile, "size")
		newView := func(class string, r ns.Rect) ns.ID {
			v := ns.Send(ns.Class(class), "alloc")
			ns.SendRect(v, "initWithFrame:", r)
			return ns.Send(v, "autorelease")
		}
		icon := newView("NSImageView", ns.Rect{W: size.X, H: size.Y})
		app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
		ns.Send(icon, "setImage:", ns.Send(app, "applicationIconImage"))
		bar := newView("NSProgressIndicator", ns.Rect{X: size.X / 16, Y: size.Y / 16, W: size.X * 7 / 8, H: size.Y / 8})
		if state == backend.ProgressIndeterminate {
			ns.Send(bar, "setIndeterminate:", 1)
			ns.Send(bar, "startAnimation:", 0)
		} else {
			ns.Send(bar, "setIndeterminate:", 0)
			ns.SendF(bar, "setMinValue:", nil, 0)
			ns.SendF(bar, "setMaxValue:", nil, 1)
			ns.SendF(bar, "setDoubleValue:", nil, value)
		}
		ns.Send(icon, "addSubview:", bar)
		ns.Send(tile, "setContentView:", icon)
	})
}
