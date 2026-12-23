//go:build linux

package wayland

import (
	"io"
	"testing"
)

// BenchmarkEncode builds a wl_surface.damage_buffer request without the
// socket write: the cost of framing and argument encoding.
func BenchmarkEncode(b *testing.B) {
	c := NewConn(nil)
	surf := newProxy[Surface](c, 6)
	c.allocate(surf)
	b.ReportAllocs()
	for b.Loop() {
		e := surf.begin(9, 1)
		e.i32(0)
		e.i32(0)
		e.i32(640)
		e.i32(480)
		if err := e.finish(); err != nil {
			b.Fatal(err)
		}
		c.wmu.Unlock()
	}
}

// BenchmarkDecodeDispatch drains a buffer of wl_pointer.motion events
// (time, surface_x, surface_y) into a handler.
func BenchmarkDecodeDispatch(b *testing.B) {
	c := NewConn(nil)
	ptr := newProxy[Pointer](c, 9)
	c.allocate(ptr)
	var sum int32
	ptr.OnMotion(func(_ uint32, x, y Fixed) { sum += int32(x) + int32(y) })
	one := build(ptr.ID(), 2, uint32(1000), int32(256*10), int32(256*20))
	const per = 256
	var batch []byte
	for range per {
		batch = append(batch, one...)
	}
	if len(batch) > 1<<15 {
		b.Fatal("batch too large")
	}
	c.rbuf = append(make([]byte, 0, len(batch)), batch...)
	b.ReportAllocs()
	for b.Loop() {
		c.r, c.w = 0, len(batch)
		n, err := c.drain()
		if err != nil || n != per {
			b.Fatalf("drained %d, %v", n, err)
		}
	}
	if sum == 0 {
		b.Fatal("handler never ran")
	}
	b.ReportMetric(float64(per), "events/op")
}

// BenchmarkRequestWrite sends requests through a real socket pair whose
// other end is drained by a goroutine.
func BenchmarkRequestWrite(b *testing.B) {
	c, s := newPair(b)
	go io.Copy(io.Discard, s)
	surf := newProxy[Surface](c, 6)
	c.allocate(surf)
	b.ReportAllocs()
	for b.Loop() {
		surf.DamageBuffer(0, 0, 640, 480)
	}
	if err := c.Err(); err != nil {
		b.Fatal(err)
	}
}
