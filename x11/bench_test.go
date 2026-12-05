//go:build unix

package x11

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
)

func BenchmarkEncodeCreateWindow(b *testing.B) {
	c := &Conn{o: binary.LittleEndian}
	p := CreateWindowParams{Parent: 0x100, X: 10, Y: 20, Width: 640, Height: 480,
		Attrs: WindowAttributes{Mask: CWBackPixel | CWEventMask, BackPixel: 1, EventMask: MaskExposure | MaskStructureNotify}}
	b.ReportAllocs()
	for b.Loop() {
		e := newRequest(c.o, opCreateWindow, 24)
		e.u32(0x200001)
		e.u32(uint32(p.Parent))
		e.i16(p.X)
		e.i16(p.Y)
		e.u16(p.Width)
		e.u16(p.Height)
		e.u16(0)
		e.u16(InputOutput)
		e.u32(0)
		e.u32(p.Attrs.Mask)
		p.Attrs.encode(e)
		out, err := e.finish(false)
		if err != nil || len(out) != 40 {
			b.Fatalf("encoded %d bytes, %v", len(out), err)
		}
		e.release()
	}
}

func BenchmarkDecodeCoreEvent(b *testing.B) {
	raw := make([]byte, 32)
	raw[0] = evConfigureNotify
	binary.LittleEndian.PutUint16(raw[20:], 640)
	if ev := decodeCore(raw, binary.LittleEndian).(*ConfigureNotifyEvent); ev.Width != 640 {
		b.Fatal("decode check failed")
	}
	b.ReportAllocs()
	for b.Loop() {
		decodeCore(raw, binary.LittleEndian)
	}
}

func BenchmarkDecodeXI2MotionEvent(b *testing.B) {
	raw := make([]byte, 32+48+8+16)
	raw[0], raw[1] = 35, 132
	binary.LittleEndian.PutUint32(raw[4:], uint32((len(raw)-32)/4))
	binary.LittleEndian.PutUint16(raw[8:], XIMotion)
	binary.LittleEndian.PutUint16(raw[50:], 1) // one word of valuator mask
	raw[80] = 3                                // axes 0 and 1 present: the mask follows the (empty) button mask
	binary.LittleEndian.PutUint16(raw[48:], 0)
	c := allExtConn(binary.LittleEndian)
	if ev, ok := c.decodeEvent(raw).(*XIDeviceEvent); !ok || len(ev.Valuators) != 2 {
		b.Fatalf("decode check failed: %#v", c.decodeEvent(raw))
	}
	b.ReportAllocs()
	for b.Loop() {
		c.decodeEvent(raw)
	}
}

type nopCloser struct{ io.Reader }

func (nopCloser) Write(p []byte) (int, error) { return len(p), nil }
func (nopCloser) Close() error                { return nil }

// BenchmarkReadEvents measures the reader's throughput: parsing, decoding
// and queueing 1024 Expose events per iteration.
func BenchmarkReadEvents(b *testing.B) {
	ev := make([]byte, 32)
	ev[0] = evExpose
	stream := bytes.Repeat(ev, 1024)
	b.SetBytes(int64(len(stream)))
	b.ReportAllocs()
	for b.Loop() {
		c := &Conn{o: binary.LittleEndian, opt: options{maxReply: 1 << 20, eventQueue: 2048}, ready: make(chan struct{})}
		c.rw = nopCloser{bytes.NewReader(stream)}
		st := newStream(c, 1<<20)
		c.readMessages(st) // ends at EOF
		if n := len(c.events); n != 1024 {
			b.Fatalf("queued %d events", n)
		}
	}
}

// BenchmarkRoundTripPipe is request, reply and decode over an in-memory
// pipe to a scripted server: the library's own cost per call without a real X server.
func BenchmarkRoundTripPipe(b *testing.B) {
	cs, ss := net.Pipe()
	go scriptedServer(ss, append([]byte{2}, make([]byte, 40)...))
	c, err := Open(context.Background(), cs)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if _, rv, err := c.GetInputFocus(ctx); err != nil || rv != 2 {
		b.Fatalf("check: %d %v", rv, err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := c.GetInputFocus(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRoundTripXvfb is GetInputFocus against a real server over its Unix socket.
func BenchmarkRoundTripXvfb(b *testing.B) {
	s := startXvfb(b)
	c := dialTest(b, s)
	ctx := context.Background()
	if err := c.Sync(ctx); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := c.Sync(ctx); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkGetImageXvfb reads back a 256x256 pixmap (256 KiB) per iteration.
func BenchmarkGetImageXvfb(b *testing.B) {
	s := startXvfb(b)
	c := dialTest(b, s)
	ctx := context.Background()
	pm, _ := c.NewPixmapID()
	c.CreatePixmap(pm, 24, c.Setup().Screens[0].Root.Drawable(), 256, 256)
	img, err := c.GetImage(ctx, ImageZPixmap, pm.Drawable(), 0, 0, 256, 256, ^uint32(0))
	if err != nil || len(img.Data) != 256*256*4 {
		b.Fatalf("check: %v", err)
	}
	b.SetBytes(int64(len(img.Data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := c.GetImage(ctx, ImageZPixmap, pm.Drawable(), 0, 0, 256, 256, ^uint32(0)); err != nil {
			b.Fatal(err)
		}
	}
}
