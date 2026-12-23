//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"image"
	"image/draw"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
	"recursiveai.org/go/oneplatform/menu"
)

// statusIconSize is the height of a status item's picture in points.
const statusIconSize = 18

// macTray is a status item on the menu bar. Methods may be called from any
// goroutine.
type macTray struct {
	d      *macDesktop
	events *queue[TrayEvent]

	// Main thread only.
	item   ns.ID
	target ns.ID
	menu   *macmenu.Menu
	items  []menu.Item
}

var trayTargets = map[ns.ID]*macTray{}

func trayTargetClass() error {
	_, err := ns.NewClass("OnePlatformStatusTarget", "NSObject", nil, []ns.Method{
		{Sel: "clicked:", Types: "v@:@", Do: func(c *ns.Call) {
			if t := trayTargets[c.Self]; t != nil {
				t.clicked()
			}
		}},
	})
	return err
}

// NewTray shows a status item. Its picture is the image of
// [TrayOptions.Icons] nearest 36 pixels, the file [TrayOptions.IconFile], or
// the system symbol or named image [TrayOptions.IconName], drawn 18 points
// high; [TrayOptions.Title] is shown beside it, and [Tooltip] on hover. With a
// menu, a click opens it; without one, a click is a [TrayEventActivate] and a
// right click a [TrayEventContextMenu]. Status has no macOS meaning. The item
// is removed when the tray or the desktop closes.
func (d *macDesktop) NewTray(ctx context.Context, o TrayOptions) (*macTray, error) {
	t := &macTray{d: d, events: newQueue[TrayEvent]()}
	var failed error
	err := d.do(ctx, func() {
		if failed = trayTargetClass(); failed != nil {
			return
		}
		// NSVariableStatusItemLength is -1.
		item := ns.SendF(ns.Send(ns.Class("NSStatusBar"), "systemStatusBar"), "statusItemWithLength:", nil, -1)
		if item == 0 {
			failed = macUnavailable("macOS status item", "a menu bar", nil)
			return
		}
		t.item = ns.Retain(item)
		t.target = ns.New("OnePlatformStatusTarget")
		trayTargets[t.target] = t
		d.trays[t] = true
		t.apply(o)
	})
	if err == nil {
		err = failed
	}
	if err != nil {
		t.events.close()
		return nil, err
	}
	return t, nil
}

func (t *macTray) apply(o TrayOptions) {
	button := ns.Send(t.item, "button")
	img := statusImage(o)
	ns.Send(button, "setImage:", img)
	title := o.Title
	if img == 0 && title == "" {
		title = macmenu.AppName()
	}
	ns.Send(button, "setTitle:", ns.String(title))
	ns.Send(button, "setImagePosition:", 2) // NSImageLeft
	tip := o.Tooltip.Title
	if o.Tooltip.Text != "" {
		if tip != "" {
			tip += "\n"
		}
		tip += o.Tooltip.Text
	}
	if tip == "" {
		ns.Send(button, "setToolTip:", 0)
	} else {
		ns.Send(button, "setToolTip:", ns.String(tip))
	}
	t.setMenu(o.Menu)
}

// statusImage returns the autoreleased picture of a status item, 0 for none.
func statusImage(o TrayOptions) ns.ID {
	var img ns.ID
	switch {
	case len(o.Icons) > 0:
		img = imageOf(nearest(o.Icons, 2*statusIconSize))
	case o.IconFile != "":
		if i := ns.Send(ns.Send(ns.Class("NSImage"), "alloc"), "initWithContentsOfFile:", ns.String(o.IconFile)); i != 0 {
			img = ns.Send(i, "autorelease")
		}
	}
	if img == 0 && o.IconName != "" {
		img = macmenu.Image(o.IconName)
	}
	if img != 0 {
		s := ns.GetPoint(img, "size")
		if s.Y > 0 {
			ns.SendF(img, "setSize:", nil, s.X*statusIconSize/s.Y, statusIconSize)
		}
	}
	return img
}

// nearest returns the image whose height is closest to h.
func nearest(images []image.Image, h int) image.Image {
	var best image.Image
	for _, i := range images {
		if i != nil && (best == nil || abs(i.Bounds().Dy()-h) < abs(best.Bounds().Dy()-h)) {
			best = i
		}
	}
	return best
}

func abs(v int) int { return max(v, -v) }

// imageOf returns an autoreleased NSImage holding a copy of m, 0 for none.
func imageOf(m image.Image) ns.ID {
	if m == nil || m.Bounds().Empty() || m.Bounds().Dx() > 4096 || m.Bounds().Dy() > 4096 {
		return 0
	}
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	rgba := image.NewRGBA(image.Rect(0, 0, w, h)) // premultiplied, as CGImage wants
	draw.Draw(rgba, rgba.Bounds(), m, m.Bounds().Min, draw.Src)
	for i := 0; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i], rgba.Pix[i+2] = rgba.Pix[i+2], rgba.Pix[i]
	}
	cg, err := ns.NewImage(rgba.Pix, w, h, rgba.Stride, true)
	if err != nil {
		return 0
	}
	defer ns.CFRelease(cg)
	i := ns.SendF(ns.Send(ns.Class("NSImage"), "alloc"), "initWithCGImage:size:", []uintptr{cg}, float64(w), float64(h))
	return ns.Send(i, "autorelease")
}

func (t *macTray) setMenu(items []menu.Item) {
	t.items = items
	button := ns.Send(t.item, "button")
	old := t.menu
	t.menu = nil
	if len(items) > 0 {
		t.menu = macmenu.Build("", macItems(items, func(id string) {
			t.events.push(TrayEvent{Kind: TrayEventMenuItem, ItemID: id})
		}, 0))
		ns.Send(t.item, "setMenu:", t.menu.ID)
	} else {
		ns.Send(t.item, "setMenu:", 0)
		ns.Send(button, "setTarget:", t.target)
		ns.Send(button, "setAction:", ns.Sel("clicked:"))
		ns.Send(button, "sendActionOn:", 1<<2|1<<4) // left and right mouse up
	}
	old.Release()
}

func (t *macTray) clicked() {
	app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
	kind := TrayEventActivate
	if ns.Send(ns.Send(app, "currentEvent"), "type") == 4 { // NSEventTypeRightMouseUp
		kind = TrayEventContextMenu
	}
	p := ns.GetPoint(ns.Class("NSEvent"), "mouseLocation")
	screen := ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "objectAtIndex:", 0)
	t.events.push(TrayEvent{Kind: kind, X: int(p.X), Y: int(ns.GetRect(screen, "frame").H - p.Y)})
}

// Events returns the channel of what the user does; it is closed when the
// tray closes.
func (t *macTray) Events() <-chan TrayEvent { return t.events.out }

// Update replaces the picture, title, tooltip and menu.
func (t *macTray) Update(o TrayOptions) {
	_ = t.d.soon(func() {
		if t.item != 0 {
			t.apply(o)
		}
	})
}

// SetMenu replaces the menu; none makes a click a [TrayEventActivate].
func (t *macTray) SetMenu(items []menu.Item) {
	_ = t.d.soon(func() {
		if t.item != 0 {
			t.setMenu(items)
		}
	})
}

// Bounds returns the item's rectangle on the desktop in points, origin at the
// top left, and whether it is on the menu bar.
func (t *macTray) Bounds() (image.Rectangle, bool) {
	var r image.Rectangle
	ok := false
	_ = t.d.soon(func() {
		win := ns.Send(ns.Send(t.item, "button"), "window")
		if t.item == 0 || win == 0 {
			return
		}
		f := ns.GetRect(win, "frame")
		screen := ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "objectAtIndex:", 0)
		y := ns.GetRect(screen, "frame").H - f.Y - f.H
		r, ok = image.Rect(int(f.X), int(y), int(f.X+f.W), int(y+f.H)), true
	})
	return r, ok
}

// Choose performs the enabled menu item at path (a label per level), as a
// click would, and reports whether there is one.
func (t *macTray) Choose(path ...string) bool {
	ok := false
	_ = t.d.soon(func() {
		if t.menu != nil {
			ok = macmenu.Choose(t.menu.ID, plainPath(path))
		}
	})
	return ok
}

// Close removes the status item. It is safe to call more than once.
func (t *macTray) Close() error {
	err := t.d.soon(t.remove)
	if err == ErrClosed {
		err = nil // closing the desktop removed it
	}
	return err
}

func (t *macTray) remove() {
	if t.item == 0 {
		return
	}
	ns.Send(ns.Send(ns.Class("NSStatusBar"), "systemStatusBar"), "removeStatusItem:", t.item)
	ns.Release(t.item)
	delete(trayTargets, t.target)
	ns.Release(t.target)
	t.menu.Release()
	t.item, t.target, t.menu = 0, 0, nil
	delete(t.d.trays, t)
	t.events.close()
}
