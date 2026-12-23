//go:build linux

package wayland

import (
	"os"
	"syscall"
	"testing"
)

// fuzzConn returns a connection with no socket and a spread of objects
// (ids 2..): event decoding is all that runs against it.
func fuzzConn(tb testing.TB) *Conn {
	c := NewConn(nil)
	add := func(p Proxy) { c.allocate(p) }
	add(newProxy[Registry](c, 1))
	add(newProxy[Keyboard](c, 8))
	add(newProxy[Pointer](c, 9))
	add(newProxy[DataDevice](c, 3))
	add(newProxy[XdgToplevel](c, 6))
	add(newProxy[Output](c, 4))
	add(newProxy[ZwpLinuxDmabufFeedbackV1](c, 5))
	add(newProxy[ZwpTextInputV3](c, 1))
	return c
}

// FuzzDecode feeds arbitrary bytes, as if from the compositor, through
// framing, argument decoding and dispatch: it must return an error or
// deliver, never panic or allocate without bound.
func FuzzDecode(f *testing.F) {
	f.Add(build(1, 0, uint32(2), uint32(3), "boom"))
	f.Add(build(1, 1, uint32(3)))
	f.Add(build(2, 0, uint32(1), "wl_compositor", uint32(6)))
	f.Add(build(3, 0, uint32(1), uint32(13)))
	f.Add(build(5, 0, uint32(serverIDBase)))
	f.Add(build(6, 3, uint32(1), uint32(2), uint32(3), uint32(4), []byte{1, 2, 3}))
	f.Add(build(7, 0, "text/plain"))
	f.Add(cat(build(1, 1, uint32(3)), build(1, 1, uint32(4))))
	f.Add([]byte{1, 0, 0, 0, 0xff, 0xff, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		c := fuzzConn(t)
		if len(data) > 1<<17 {
			data = data[:1<<17]
		}
		c.rbuf = append([]byte(nil), data...)
		c.w = len(data)
		for i := 0; i < 2; i++ {
			fd, err := os.Open("/dev/null")
			if err != nil {
				t.Skip("no /dev/null")
			}
			n, _ := syscall.Dup(int(fd.Fd()))
			fd.Close()
			c.fdq = append(c.fdq, n)
		}
		c.drain()
		c.dropFDs()
	})
}
