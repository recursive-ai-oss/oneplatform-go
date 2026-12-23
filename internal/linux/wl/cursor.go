//go:build linux

package wl

// Without wp_cursor_shape_v1 the client draws the pointer itself, from the
// user's cursor theme.

import (
	"math"
	"os"
	"strconv"

	"recursiveai.org/go/oneplatform/internal/linux/xcursor"
	"recursiveai.org/go/oneplatform/internal/wayland"
)

// cursorSize is the size of a pointer in logical pixels, unless XCURSOR_SIZE
// says otherwise.
const cursorSize = 24

type cursorKey struct {
	shape Cursor
	scale int
}

type cursorImage struct {
	pool       *wayland.MappedPool
	buf        *wayland.Buffer
	hotX, hotY int
}

type themeCursors struct {
	theme  xcursor.Theme
	size   int
	surf   *wayland.Surface
	images map[cursorKey]*cursorImage
}

// shapesByCompositor reports whether wp_cursor_shape_v1 is to be used where
// offered; ONEPLATFORM_CURSOR_SHAPE=off draws every shape from the theme.
func shapesByCompositor() bool { return os.Getenv("ONEPLATFORM_CURSOR_SHAPE") != "off" }

func (s *Seat) themeCursor(c Cursor) {
	t := s.themed
	if t == nil {
		size, err := strconv.Atoi(os.Getenv("XCURSOR_SIZE"))
		if err != nil || size < 1 || size > 256 {
			size = cursorSize
		}
		t = &themeCursors{theme: xcursor.FromEnv(), size: size, surf: s.d.comp.CreateSurface(), images: map[cursorKey]*cursorImage{}}
		s.themed = t
	}
	scale := 1
	if w := s.ptrFocus; w != nil && w.scale > 1 {
		scale = min(int(math.Ceil(w.scale)), 4)
	}
	key := cursorKey{c, scale}
	img := t.images[key]
	if img == nil {
		if img = s.loadCursor(c, scale); img == nil {
			return
		}
		t.images[key] = img
	}
	if t.surf.Version() >= 3 {
		t.surf.SetBufferScale(int32(scale))
	}
	t.surf.Attach(img.buf, 0, 0)
	t.surf.Damage(0, 0, math.MaxInt32, math.MaxInt32)
	t.surf.Commit()
	s.ptr.SetCursor(s.enterSer, t.surf, int32(img.hotX/scale), int32(img.hotY/scale))
}

func (s *Seat) loadCursor(c Cursor, scale int) *cursorImage {
	t := s.themed
	shape := "default"
	if int(c) < len(xcursor.Shapes) {
		shape = xcursor.Shapes[c]
	}
	pic, ok := t.theme.Load(shape, t.size*scale)
	if !ok {
		if pic, ok = t.theme.Load("default", t.size*scale); !ok {
			pic = xcursor.Arrow()
		}
	}
	// The buffer must be a whole number of surface units.
	w, h := (pic.Width+scale-1)/scale*scale, (pic.Height+scale-1)/scale*scale
	pool, err := wayland.NewMappedPool(s.d.shm, w*h*4)
	if err != nil {
		return nil
	}
	for y := range pic.Height {
		copy(pool.Data()[y*w*4:], pic.Pix[y*pic.Width*4:(y+1)*pic.Width*4])
	}
	buf, err := pool.Buffer(0, int32(w), int32(h), int32(w*4), wayland.ShmFormatArgb8888)
	if err != nil {
		pool.Close()
		return nil
	}
	return &cursorImage{pool: pool, buf: buf, hotX: pic.HotX, hotY: pic.HotY}
}
