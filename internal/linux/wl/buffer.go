//go:build linux

package wl

import (
	"errors"
	"fmt"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// ErrBusy is returned by Present when the compositor still holds every
// buffer of the window. Wait for the next FrameEvent (or any event) and try
// again.
var ErrBusy = errors.New("wl: every buffer is still held by the compositor")

// ringSize is how many buffers a window cycles through. Three covers a
// compositor that holds one buffer on screen and one it is about to show.
const ringSize = 4

// maxBufferBytes bounds one window buffer (16384 x 16384 x 4 would be 1 GiB;
// this caps below that).
const maxBufferBytes = 512 << 20

// ring is a set of equally sized wl_shm buffers cut from one pool. Buffers
// are reused as soon as the compositor releases them, so a steady
// animation allocates nothing.
type ring struct {
	shm           *wayland.Shm
	pool          *wayland.MappedPool
	width, height int
	stride        int
	bufs          [ringSize]ringBuf
	next          int
}

type ringBuf struct {
	buf  *wayland.Buffer
	busy bool
}

func (r *ring) size() int { return r.stride * r.height }

// ensure makes the ring match w x h, rebuilding it when the size changed.
func (r *ring) ensure(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("wl: buffer size %dx%d", w, h)
	}
	if r.pool != nil && r.width == w && r.height == h {
		return nil
	}
	if int64(w)*4*int64(h)*ringSize > maxBufferBytes*ringSize || int64(w)*4*int64(h) > maxBufferBytes {
		return fmt.Errorf("wl: buffer %dx%d too large", w, h)
	}
	r.release()
	r.width, r.height, r.stride = w, h, w*4
	pool, err := wayland.NewMappedPool(r.shm, r.size()*ringSize)
	if err != nil {
		return err
	}
	r.pool = pool
	for i := range r.bufs {
		b, err := pool.Buffer(int32(i*r.size()), int32(w), int32(h), int32(r.stride), wayland.ShmFormatArgb8888)
		if err != nil {
			r.release()
			return err
		}
		i := i
		b.OnRelease(func() { r.bufs[i].busy = false })
		r.bufs[i] = ringBuf{buf: b}
	}
	return nil
}

// acquire returns a free buffer and its pixels (stride*height bytes).
func (r *ring) acquire() (int, []byte, error) {
	for k := 0; k < ringSize; k++ {
		i := (r.next + k) % ringSize
		if !r.bufs[i].busy {
			r.next = (i + 1) % ringSize
			return i, r.pool.Data()[i*r.size() : (i+1)*r.size()], nil
		}
	}
	return 0, nil, ErrBusy
}

func (r *ring) release() {
	for i := range r.bufs {
		if r.bufs[i].buf != nil {
			r.bufs[i].buf.Destroy()
		}
		r.bufs[i] = ringBuf{}
	}
	if r.pool != nil {
		r.pool.Close()
		r.pool = nil
	}
}
