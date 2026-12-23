//go:build linux

package wl

import (
	"recursiveai.org/go/oneplatform/internal/wayland"
)

// Icon is one window icon image: non-premultiplied RGBA, row by row.
type Icon struct {
	Width, Height int
	RGBA          []byte
}

// Bounds on what one icon may ask of shared memory.
const (
	maxIconImages = 16
	maxIconEdge   = 1024
	maxIconName   = 255
)

// toplevelIcon is an icon on a window, with the pixels it refers to.
type toplevelIcon struct {
	icon *wayland.XdgToplevelIconV1
	pool *wayland.MappedPool
	bufs []*wayland.Buffer
}

// release frees the icon.
//
// xdg-toplevel-icon-v1: a buffer outlives the icon it was added to.
func (t *toplevelIcon) release() {
	if t == nil {
		return
	}
	t.icon.Destroy()
	for _, b := range t.bufs {
		b.Destroy()
	}
	if t.pool != nil {
		t.pool.Close()
	}
}

// SetIcon gives a toplevel its icon: images in several sizes, a name from the
// icon theme, or both. An image that is not square is centred on one. It
// reports false, changing nothing, for a window that is not a toplevel, a
// compositor without xdg-toplevel-icon, or when there is neither a usable
// image nor a name.
func (w *Window) SetIcon(images []Icon, name string) bool {
	if w.closed || w.top == nil || w.d.icons == nil {
		return false
	}
	var usable []Icon
	size := 0
	for _, ic := range images {
		if len(usable) == maxIconImages || ic.Width <= 0 || ic.Height <= 0 || ic.Width > maxIconEdge ||
			ic.Height > maxIconEdge || len(ic.RGBA) < ic.Width*ic.Height*4 {
			continue
		}
		edge := max(ic.Width, ic.Height)
		size += edge * edge * 4
		usable = append(usable, ic)
	}
	if len(name) > maxIconName {
		name = ""
	}
	if len(usable) == 0 && name == "" {
		return false
	}
	t := &toplevelIcon{}
	if len(usable) > 0 {
		pool, err := wayland.NewMappedPool(w.d.shm, size)
		if err != nil {
			return false
		}
		t.pool = pool
	}
	t.icon = w.d.icons.CreateIcon()
	if name != "" {
		t.icon.SetName(name)
	}
	offset := 0
	for _, ic := range usable {
		edge := max(ic.Width, ic.Height)
		n := edge * edge * 4
		squarePremultiplied(t.pool.Data()[offset:offset+n], edge, ic)
		b, err := t.pool.Buffer(int32(offset), int32(edge), int32(edge), int32(edge*4), wayland.ShmFormatArgb8888)
		if err != nil {
			t.release()
			return false
		}
		t.icon.AddBuffer(b, 1)
		t.bufs = append(t.bufs, b)
		offset += n
	}
	old := w.icon
	w.icon = t
	if !w.hidden {
		w.sendIcon()
		w.surf.Commit() // the icon takes effect with a commit
	}
	old.release()
	return true
}

func (w *Window) sendIcon() {
	if w.icon != nil {
		w.d.icons.SetIcon(w.top, w.icon.icon)
	}
}

// squarePremultiplied draws ic in the middle of a cleared edge x edge square
// in the byte order of wl_shm's ARGB8888, which is premultiplied.
func squarePremultiplied(dst []byte, edge int, ic Icon) {
	clear(dst)
	left, top := (edge-ic.Width)/2, (edge-ic.Height)/2
	for y := range ic.Height {
		src := ic.RGBA[y*ic.Width*4:]
		row := dst[((top+y)*edge+left)*4:]
		for x := range ic.Width {
			p := src[x*4 : x*4+4]
			a := uint32(p[3])
			row[x*4] = byte((uint32(p[2])*a + 127) / 255)
			row[x*4+1] = byte((uint32(p[1])*a + 127) / 255)
			row[x*4+2] = byte((uint32(p[0])*a + 127) / 255)
			row[x*4+3] = p[3]
		}
	}
}
