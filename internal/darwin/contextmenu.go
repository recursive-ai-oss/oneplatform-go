//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
	"recursiveai.org/go/oneplatform/menu"
)

var _ backend.ContextMenuer = (*win)(nil)

// contextMenu is a menu waiting for the next Pump, or being tracked.
type contextMenu struct {
	w      *win
	items  []menu.Item
	at     ns.Point // content coordinates, top left origin
	menu   ns.ID    // while tracked
	ended  bool
	chosen string
}

func (w *win) ContextMenuSupported() bool { return ns.IsMainThread() }

// ShowContextMenu leaves the menu for Pump: AppKit tracks a popup menu inside
// the call that opens it, and the program expects this one to return.
func (w *win) ShowContextMenu(items []menu.Item, x, y float32) error {
	if w.closed {
		return backend.ErrClosed
	}
	w.b.menus = append(w.b.menus, &contextMenu{w: w, items: items, at: ns.Point{X: float64(x), Y: float64(y)}})
	w.b.Wake()
	return nil
}

func (w *win) EndContextMenu(id string) {
	for i, m := range w.b.menus {
		if m.w == w {
			w.b.menus = append(w.b.menus[:i], w.b.menus[i+1:]...)
			w.b.emit(event.ContextMenuClosed{Target: w.target(), ID: id})
			w.b.Wake()
			return
		}
	}
	if m := w.b.tracking; m != nil && m.w == w && !m.ended {
		m.ended, m.chosen = true, id
		ns.Send(m.menu, "cancelTracking")
	}
}

// menuTurnInterval is how often the program is let run while a menu is open.
const menuTurnInterval = 50 * time.Millisecond

// trackMenus shows the waiting menus, one after the other.
func (b *be) trackMenus() {
	for len(b.menus) > 0 && b.tracking == nil {
		m := b.menus[0]
		b.menus = b.menus[1:]
		b.tracking = m
		id := ""
		if !m.w.closed {
			ns.Pool(func() {
				menu := macmenu.Build("", barItems(m.items, func(chosen string) { id = chosen }))
				defer menu.Release()
				m.menu = menu.ID
				h := ns.GetRect(m.w.view, "bounds").H
				stop := every(menuTurnInterval, func() {
					if b.tracking != m || b.menuTurn == nil || b.delivering {
						return
					}
					// As during a live resize, the program must not pump from here.
					b.delivering = true
					defer func() { b.delivering = false }()
					b.drain()
					b.menuTurn()
				})
				defer stop()
				ns.SendF(menu.ID, "popUpMenuPositioningItem:atLocation:inView:", []uintptr{0, uintptr(m.w.view)}, m.at.X, h-m.at.Y)
			})
		}
		if m.ended {
			id = m.chosen
		}
		b.tracking = nil
		b.emit(event.ContextMenuClosed{Target: event.Target{Window: m.w.id}, ID: id})
	}
}
