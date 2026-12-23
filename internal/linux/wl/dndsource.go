//go:build linux

package wl

import (
	"image"
	"maps"
	"math"
	"os"
	"slices"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// dragSource is the drag this client started.
type dragSource struct {
	s      *Seat
	w      *Window
	src    *wayland.DataSource
	data   map[string][]byte
	action wayland.DataDeviceManagerDndAction
	done   func(wayland.DataDeviceManagerDndAction)
	icon   dragIcon
}

// dragIcon is the surface the compositor draws under the pointer.
type dragIcon struct {
	surf *wayland.Surface
	vp   *wayland.WpViewport
	ring ring
}

// SetDragPicture sets the picture of the next StartDrag, nil for none: pixels
// at the window's scale, with hot the point under the pointer.
func (w *Window) SetDragPicture(img *image.RGBA, hot image.Point) {
	w.dragImage, w.dragHot = img, hot
}

// newIcon makes the surface start_drag is given.
func (d *dragSource) newIcon() *wayland.Surface {
	if d.w.dragImage == nil {
		return nil
	}
	d.icon.surf = d.w.d.comp.CreateSurface()
	return d.icon.surf
}

// drawIcon gives the icon surface its picture, after start_drag gave it the
// role.
func (d *dragSource) drawIcon() {
	s := d.icon.surf
	if s == nil {
		return
	}
	img, scale := d.w.dragImage, d.w.scale
	bw, bh := img.Rect.Dx(), img.Rect.Dy()
	w, h := max(int(math.Round(float64(bw)/scale)), 1), max(int(math.Round(float64(bh)/scale)), 1)
	if d.w.d.viewport != nil {
		d.icon.vp = d.w.d.viewport.GetViewport(s)
		d.icon.vp.SetDestination(int32(w), int32(h))
	}
	d.icon.ring.shm = d.w.d.shm
	if err := d.icon.ring.ensure(bw, bh); err != nil {
		return // no picture; the drag goes on
	}
	i, pix, err := d.icon.ring.acquire()
	if err != nil {
		return
	}
	for y := range bh {
		row := img.Pix[y*img.Stride : y*img.Stride+bw*4]
		for x := 0; x < len(row); x += 4 {
			// ARGB8888 is B, G, R, A in memory.
			o := y*bw*4 + x
			pix[o], pix[o+1], pix[o+2], pix[o+3] = row[x+2], row[x+1], row[x], row[x+3]
		}
	}
	x, y := -int32(math.Round(float64(d.w.dragHot.X)/scale)), -int32(math.Round(float64(d.w.dragHot.Y)/scale))
	if s.Version() >= 5 {
		// wl_surface.attach: from version 5 the offset goes through offset.
		s.Attach(d.icon.ring.bufs[i].buf, 0, 0)
		s.Offset(x, y)
	} else {
		s.Attach(d.icon.ring.bufs[i].buf, x, y)
	}
	s.Damage(0, 0, int32(w), int32(h))
	s.Commit()
}

func (i *dragIcon) destroy() {
	if i.surf == nil {
		return
	}
	i.ring.release()
	if i.vp != nil {
		i.vp.Destroy()
	}
	i.surf.Destroy()
	i.surf = nil
}

// CanStartDrag reports whether [Window.StartDrag] can work: it takes a data
// device manager of version 3, the first that says how a drag ended.
func (w *Window) CanStartDrag() bool {
	s := w.d.seat
	return s != nil && s.ddm != nil && s.ddm.Version() >= 3
}

// StartDrag offers data, by MIME type, from the window while the latest press
// is held. done runs once, with the action the target took or none. It reports
// false where the compositor cannot say how a drag ended (no data device
// manager of version 3) or nothing has been pressed.
func (w *Window) StartDrag(data map[string][]byte, actions wayland.DataDeviceManagerDndAction, done func(wayland.DataDeviceManagerDndAction)) bool {
	s := w.d.seat
	if !w.CanStartDrag() || s.pressSerial == 0 || actions == 0 {
		return false
	}
	if s.source != nil {
		s.source.end(0)
	}
	d := &dragSource{s: s, w: w, src: s.ddm.CreateDataSource(), data: data, done: done}
	for _, m := range slices.Sorted(maps.Keys(data)) {
		d.src.Offer(m)
	}
	d.src.SetActions(actions)
	d.src.OnSend(func(mime string, fd *os.File) {
		b, ok := d.data[mime]
		if !ok {
			fd.Close()
			return
		}
		go func() { // the reader may be slow; never block the loop on the pipe
			defer fd.Close()
			_, _ = fd.Write(b)
		}()
	})
	d.src.OnAction(func(a wayland.DataDeviceManagerDndAction) { d.action = a })
	d.src.OnCancelled(func() { d.end(0) })
	d.src.OnDndFinished(func() { d.end(d.action) })
	s.source = d
	s.ddev.StartDrag(d.src, w.surf, d.newIcon(), s.pressSerial)
	d.drawIcon()
	return true
}

// CancelDrag ends the drag the window started, if it is still running.
func (w *Window) CancelDrag() {
	if s := w.d.seat; s != nil && s.source != nil && s.source.w == w {
		s.source.end(0)
	}
}

// end destroys the source, which cancels a drag still running.
func (d *dragSource) end(a wayland.DataDeviceManagerDndAction) {
	if d.s.source != d {
		return
	}
	d.s.source = nil
	d.src.Destroy()
	d.icon.destroy()
	d.done(a)
}
