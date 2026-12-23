//go:build unix

package x11

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
)

// fakeServer is a scripted X server on a Unix socket pair, so the wire
// layer is tested without a display: the tests build the server's bytes.
type fakeServer struct {
	t   testing.TB
	c   *net.UnixConn
	seq uint16
	mu  sync.Mutex
}

// startFake connects a client Conn to a fake server that completes the
// setup with the given resource id base and mask and a 262140-byte maximum request.
func startFake(t testing.TB, base, mask uint32, opts ...Option) (*Conn, *fakeServer) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(fd int, name string) *net.UnixConn {
		f := os.NewFile(uintptr(fd), name)
		nc, err := net.FileConn(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		return nc.(*net.UnixConn)
	}
	cli, srv := mk(fds[0], "client"), mk(fds[1], "server")
	fs := &fakeServer{t: t, c: srv}
	t.Cleanup(func() { srv.Close() })
	go func() {
		hdr := make([]byte, 12)
		if _, err := io.ReadFull(srv, hdr); err != nil {
			return
		}
		n, d := int(binary.LittleEndian.Uint16(hdr[6:])), int(binary.LittleEndian.Uint16(hdr[8:]))
		io.ReadFull(srv, make([]byte, pad4(n)+pad4(d)))
		srv.Write(fakeSetupReply(base, mask))
		// Answer the BIG-REQUESTS probe: not present.
		fs.readRequest()
		fs.reply(fs.lastSeq(), 0, []byte{0, 0, 0, 0})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Open(ctx, cli, append([]Option{WithAuth("MIT-MAGIC-COOKIE-1", make([]byte, 16))}, opts...)...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c, fs
}

// fakeSetupReply builds a success reply with one screen, two depths and three visuals.
func fakeSetupReply(base, mask uint32) []byte {
	le := binary.LittleEndian
	vendor := "fake"
	var b []byte
	b = le.AppendUint32(b, 11000000) // release
	b = le.AppendUint32(b, base)
	b = le.AppendUint32(b, mask)
	b = le.AppendUint32(b, 256) // motion buffer
	b = le.AppendUint16(b, uint16(len(vendor)))
	b = le.AppendUint16(b, 0xffff) // max request length
	b = append(b, 1, 2)            // roots, formats
	b = append(b, 0, 0, 32, 32)    // image byte order, bitmap bit order, scanline unit, pad
	b = append(b, 8, 255, 0, 0, 0, 0)
	b = append(b, vendor...)
	b = append(b, make([]byte, pad4(len(vendor))-len(vendor))...)
	b = append(b, 1, 1, 32, 0, 0, 0, 0, 0)   // format depth 1
	b = append(b, 24, 32, 32, 0, 0, 0, 0, 0) // format depth 24
	// screen
	for _, v := range []uint32{0x100, 0x20, 0xffffff, 0, 0} {
		b = le.AppendUint32(b, v)
	}
	b = le.AppendUint16(b, 800)
	b = le.AppendUint16(b, 600)
	b = le.AppendUint16(b, 211)
	b = le.AppendUint16(b, 158)
	b = le.AppendUint16(b, 1)
	b = le.AppendUint16(b, 1)
	b = le.AppendUint32(b, 0x21) // root visual
	b = append(b, 0, 0, 24, 2)   // backing stores, save unders, root depth, ndepths
	for _, d := range []struct {
		depth uint8
		vis   []uint32
	}{{24, []uint32{0x21, 0x22}}, {32, []uint32{0x23}}} {
		b = append(b, d.depth, 0)
		b = le.AppendUint16(b, uint16(len(d.vis)))
		b = append(b, 0, 0, 0, 0)
		for _, id := range d.vis {
			b = le.AppendUint32(b, id)
			b = append(b, 4, 8)
			b = le.AppendUint16(b, 256)
			b = le.AppendUint32(b, 0xff0000)
			b = le.AppendUint32(b, 0xff00)
			b = le.AppendUint32(b, 0xff)
			b = append(b, 0, 0, 0, 0)
		}
	}
	head := []byte{1, 0, 11, 0, 0, 0, 0, 0}
	le.PutUint16(head[6:], uint16(len(b)/4))
	return append(head, b...)
}

// readRequest reads one request: its opcodes, body after the 4-byte header,
// and any descriptors that came with it. It handles the BIG-REQUESTS form.
func (s *fakeServer) readRequest() (major, minor uint8, body []byte, fds []*os.File) {
	s.t.Helper()
	hdr := make([]byte, 4)
	oob := make([]byte, syscall.CmsgSpace(4*8))
	n, oobn, _, _, err := s.c.ReadMsgUnix(hdr, oob)
	if err != nil {
		s.t.Errorf("fake server read: %v", err)
		return
	}
	if n < 4 {
		io.ReadFull(s.c, hdr[n:])
	}
	if oobn > 0 {
		msgs, _ := syscall.ParseSocketControlMessage(oob[:oobn])
		for _, m := range msgs {
			rs, _ := syscall.ParseUnixRights(&m)
			for _, fd := range rs {
				fds = append(fds, os.NewFile(uintptr(fd), "received"))
			}
		}
	}
	words := int(binary.LittleEndian.Uint16(hdr[2:]))
	var ext []byte
	if words == 0 {
		ext = make([]byte, 4)
		io.ReadFull(s.c, ext)
		words = int(binary.LittleEndian.Uint32(ext)) - 1 // counts itself
		words++
		body = make([]byte, 4*words-8)
	} else {
		body = make([]byte, 4*words-4)
	}
	io.ReadFull(s.c, body)
	s.mu.Lock()
	s.seq++
	s.mu.Unlock()
	return hdr[0], hdr[1], body, fds
}

func (s *fakeServer) lastSeq() uint16 { s.mu.Lock(); defer s.mu.Unlock(); return s.seq }

// reply sends a reply for the request with sequence number seq.
func (s *fakeServer) reply(seq uint16, b1 byte, rest []byte, fds ...*os.File) {
	s.t.Helper()
	if len(rest) < 24 {
		rest = append(rest, make([]byte, 24-len(rest))...)
	}
	rest = append(rest, make([]byte, pad4(len(rest))-len(rest))...)
	b := []byte{1, b1, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(b[2:], seq)
	binary.LittleEndian.PutUint32(b[4:], uint32((len(rest)-24)/4))
	b = append(b, rest...)
	s.send(b, fds...)
}

func (s *fakeServer) send(b []byte, fds ...*os.File) {
	s.t.Helper()
	var oob []byte
	if len(fds) > 0 {
		var ints []int
		for _, f := range fds {
			ints = append(ints, int(f.Fd()))
		}
		oob = syscall.UnixRights(ints...)
	}
	if _, _, err := s.c.WriteMsgUnix(b, oob, nil); err != nil {
		s.t.Errorf("fake server write: %v", err)
	}
	runtime.KeepAlive(fds)
}

func (s *fakeServer) event(code byte, seq uint16, rest ...byte) {
	b := make([]byte, 32)
	b[0] = code
	binary.LittleEndian.PutUint16(b[2:], seq)
	copy(b[4:], rest)
	s.send(b)
}

func (s *fakeServer) errorMsg(code byte, seq uint16, bad uint32, major uint8) {
	b := make([]byte, 32)
	b[1] = code
	binary.LittleEndian.PutUint16(b[2:], seq)
	binary.LittleEndian.PutUint32(b[4:], bad)
	b[10] = major
	s.send(b)
}

func TestSetupParsedFromServer(t *testing.T) {
	c, _ := startFake(t, 0x400000, 0x1fffff)
	s := c.Setup()
	if s.Vendor != "fake" || s.ReleaseNumber != 11000000 || s.MinKeycode != 8 || s.MaxKeycode != 255 {
		t.Fatalf("setup = %+v", s)
	}
	if len(s.Formats) != 2 || s.Formats[1] != (PixmapFormat{24, 32, 32}) {
		t.Errorf("formats = %+v", s.Formats)
	}
	sc := c.Screen(0)
	if sc.Root != 0x100 || sc.WidthPixels != 800 || sc.HeightMM != 158 || sc.RootDepth != 24 || len(sc.Depths) != 2 {
		t.Fatalf("screen = %+v", sc)
	}
	v, depth, ok := sc.Visual(0x23)
	if !ok || depth != 32 || v.RedMask != 0xff0000 || v.ColormapEntries != 256 {
		t.Errorf("visual 0x23 = %+v depth %d ok %v", v, depth, ok)
	}
	if c.Screen(1) != nil {
		t.Error("Screen(1) should be nil")
	}
}

func TestSetupRefused(t *testing.T) {
	fds, _ := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	f1, f2 := os.NewFile(uintptr(fds[0]), "c"), os.NewFile(uintptr(fds[1]), "s")
	cli, _ := net.FileConn(f1)
	srv, _ := net.FileConn(f2)
	f1.Close()
	f2.Close()
	go func() {
		io.ReadFull(srv, make([]byte, 12)) // setup request without authorization
		reason := "No protocol specified"
		b := []byte{0, byte(len(reason)), 11, 0, 0, 0, 0, 0}
		b = append(b, reason...)
		b = append(b, make([]byte, pad4(len(reason))-len(reason))...)
		binary.LittleEndian.PutUint16(b[6:], uint16(len(b)-8)/4)
		srv.Write(b)
	}()
	_, err := Open(context.Background(), cli)
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason != "No protocol specified" {
		t.Fatalf("Open = %v", err)
	}
}

func TestRepliesMatchBySequenceWithEventsBetween(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff)
	done := make(chan struct{})
	// A call is made once the server has the one before it, which numbers them.
	read := [3]chan struct{}{make(chan struct{}), make(chan struct{}), make(chan struct{})}
	go func() {
		defer close(done)
		for i := range 3 {
			srv.readRequest()
			close(read[i])
		}
		base := srv.lastSeq() - 3
		srv.event(evMapNotify, base+1) // an event before the first reply
		srv.reply(base+1, 2, []byte{0x11, 0, 0, 0})
		srv.event(evExpose, base+2)
		srv.reply(base+2, 1, []byte{0x22, 0, 0, 0})
		srv.reply(base+3, 0, []byte{0x33, 0, 0, 0})
	}()
	type res struct {
		w  Window
		rv uint8
		e  error
	}
	var out [3]res
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i > 0 {
				<-read[i-1]
			}
			out[i].w, out[i].rv, out[i].e = c.GetInputFocus(testCtx(t))
		}()
	}
	wg.Wait()
	<-done
	for i, want := range []Window{0x11, 0x22, 0x33} {
		if out[i].e != nil || out[i].w != want {
			t.Errorf("call %d = %+v, want focus %#x", i, out[i], want)
		}
	}
	if out[0].rv != 2 || out[1].rv != 1 {
		t.Errorf("revert bytes = %d %d", out[0].rv, out[1].rv)
	}
	ev1, _ := c.Poll()
	ev2, _ := c.Poll()
	if _, ok := ev1.(*MapNotifyEvent); !ok {
		t.Errorf("first event = %T", ev1)
	}
	if _, ok := ev2.(*ExposeEvent); !ok {
		t.Errorf("second event = %T", ev2)
	}
}

func TestErrorGoesToTheCallOrTheQueue(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff)
	go func() {
		srv.readRequest() // MapWindow, no reply
		srv.readRequest() // GetGeometry
		base := srv.lastSeq()
		srv.errorMsg(byte(BadWindow), base-1, 0x1234, opMapWindow)
		srv.errorMsg(byte(BadDrawable), base, 0x5678, opGetGeometry)
	}()
	c.MapWindow(0x1234)
	_, err := c.GetGeometry(testCtx(t), 0x5678)
	var xe *Error
	if !errors.As(err, &xe) || xe.Code != BadDrawable || xe.BadValue != 0x5678 {
		t.Fatalf("call error = %v", err)
	}
	ev, err := c.Next(testCtx(t))
	xe, ok := ev.(*Error)
	if err != nil || !ok || xe.Code != BadWindow || xe.Major != opMapWindow {
		t.Fatalf("queued = %#v, %v", ev, err)
	}
}

func TestOversizedReplyClosesConnection(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff, WithMaxReply(1<<16))
	go func() {
		srv.readRequest()
		b := make([]byte, 32)
		b[0] = 1
		binary.LittleEndian.PutUint16(b[2:], srv.lastSeq())
		binary.LittleEndian.PutUint32(b[4:], 1<<26) // claims 256 MiB
		srv.send(b)
	}()
	_, _, err := c.GetInputFocus(testCtx(t))
	if !errors.Is(err, ErrReplyTooLarge) {
		t.Fatalf("err = %v", err)
	}
	<-c.Done()
}

func TestClaimedLengthDoesNotAllocateUpFront(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff, WithMaxReply(1<<30))
	go func() {
		srv.readRequest()
		b := make([]byte, 64)
		b[0] = 1
		binary.LittleEndian.PutUint16(b[2:], srv.lastSeq())
		binary.LittleEndian.PutUint32(b[4:], 100<<20/4) // claims 100 MiB, sends 32 more bytes, then hangs up
		srv.send(b)
		srv.c.Close()
	}()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, err := c.GetInputFocus(testCtx(t))
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("expected an error from the truncated reply")
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 8<<20 {
		t.Fatalf("allocated %d MiB for a 64-byte message", grown>>20)
	}
}

func TestEventQueueIsBounded(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff, WithEventQueue(8))
	go func() {
		srv.readRequest()
		for i := range 100 {
			srv.event(evMapNotify, 0, 0, 0, 0, 0, byte(i)) // window id low byte i
		}
		srv.reply(srv.lastSeq(), 0, nil)
	}()
	if _, _, err := c.GetInputFocus(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	if got := c.Dropped(); got != 92 {
		t.Errorf("dropped = %d, want 92", got)
	}
	ev, _ := c.Poll()
	if w := ev.(*MapNotifyEvent).Window; w != 92 {
		t.Errorf("oldest kept event is %d, want 92 (the oldest were dropped)", w)
	}
	n := 1
	for {
		if _, ok := c.Poll(); !ok {
			break
		}
		n++
	}
	if n != 8 {
		t.Errorf("queued = %d, want 8", n)
	}
}

func TestFileDescriptorsBothWays(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff)
	shm := &SHM{c: c, Info: ExtInfo{MajorOpcode: 130}, Major: 1, Minor: 2}
	dri := &DRI3{c: c, Info: ExtInfo{MajorOpcode: 131}, Major: 1, Minor: 2}
	f, err := os.CreateTemp(t.TempDir(), "seg")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := make(chan []*os.File, 3)
	served := make(chan struct{})
	defer func() { <-served }() // the server goroutine is done with f before it is closed
	go func() {
		defer close(served)
		major, minor, body, fds := srv.readRequest() // ShmAttachFd
		if major != 130 || minor != shmAttachFd || len(body) != 8 || len(fds) != 1 {
			t.Errorf("attach fd request = %d.%d, %d body bytes, %d fds", major, minor, len(body), len(fds))
		}
		got <- fds
		major, minor, body, fds = srv.readRequest() // DRI3PixmapFromBuffers
		if major != 131 || minor != dri3PixmapFromBuffers || len(body) != 60 || len(fds) != 2 {
			t.Errorf("pixmap-from-buffers = %d.%d, %d body bytes, %d fds", major, minor, len(body), len(fds))
		} else if body[8] != 2 || binary.LittleEndian.Uint64(body[52:]) != 0x0300000000000001 {
			t.Errorf("pixmap-from-buffers body = % x", body)
		} else if binary.LittleEndian.Uint32(body[16:]) != 4096 || binary.LittleEndian.Uint32(body[20:]) != 64 {
			t.Errorf("plane 0 stride/offset wrong: % x", body[16:24])
		}
		got <- fds
		srv.readRequest() // DRI3Open: answer with the received-ish descriptor
		srv.reply(srv.lastSeq(), 1, nil, f)
	}()
	if err := shm.AttachFd(7, f, true); err != nil {
		t.Fatal(err)
	}
	g, _ := os.CreateTemp(t.TempDir(), "plane")
	defer g.Close()
	err = dri.PixmapFromBuffers(5, 6, 64, 64, []Plane{{FD: f, Stride: 4096, Offset: 64}, {FD: g, Stride: 2048}}, 24, 32, 0x0300000000000001)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := dri.Open(testCtx(t), 0x100, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()
	// The descriptor the server received refers to the same file.
	rf := (<-got)[0]
	defer rf.Close()
	if _, err := f.WriteString("hello"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err := rf.ReadAt(buf, 0); err != nil || string(buf) != "hello" {
		t.Errorf("server's fd read %q, %v", buf, err)
	}
	// And the one the client received from the reply too.
	if _, err := fd.ReadAt(buf, 0); err != nil || string(buf) != "hello" {
		t.Errorf("client's fd read %q, %v", buf, err)
	}
	for _, x := range <-got {
		x.Close()
	}
}

func TestBigRequestEncoding(t *testing.T) {
	c, _ := startFake(t, 0x200000, 0x1fffff)
	e := newRequest(c.o, opPutImage, 2)
	e.raw(make([]byte, 4*70000))
	if _, err := e.finish(false); !errors.Is(err, ErrRequestTooLarge) {
		t.Fatalf("finish(false) = %v", err)
	}
	e = newRequest(c.o, opPutImage, 2)
	e.raw(make([]byte, 4*70000-4))
	b, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}
	// Header words (4 bytes) + 70000 words of payload and one extra length word.
	if binary.LittleEndian.Uint16(b[2:]) != 0 || binary.LittleEndian.Uint32(b[4:]) != 70001 || len(b) != 4*70001 {
		t.Fatalf("big request header % x, len %d", b[:8], len(b))
	}
}

func TestResourceIDs(t *testing.T) {
	c, _ := startFake(t, 0x600000, 0x1fffff)
	a, _ := c.NewID()
	b, _ := c.NewID()
	if a != 0x600000 || b != 0x600001 {
		t.Fatalf("ids %#x %#x", a, b)
	}
	c.ReleaseID(a)
	if x, _ := c.NewID(); x != a {
		t.Errorf("released id not reused: %#x", x)
	}
	// Shifted mask, tiny range: exhaustion is an error value, id 0 is never handed out.
	c2, _ := startFake(t, 0, 0x30)
	var ids []uint32
	for {
		id, err := c2.NewID()
		if err != nil {
			if !errors.Is(err, ErrIDsExhausted) {
				t.Fatal(err)
			}
			break
		}
		ids = append(ids, id)
	}
	if len(ids) != 3 || ids[0] != 0x10 || ids[2] != 0x30 {
		t.Errorf("ids = %#x", ids)
	}
}

func TestDecodeKnownEvents(t *testing.T) {
	mk := func(code byte, fill func(b []byte)) []byte {
		b := make([]byte, 32)
		b[0] = code
		binary.LittleEndian.PutUint16(b[2:], 0x1234)
		fill(b)
		return b
	}
	le := binary.LittleEndian
	cn := decodeCore(mk(evConfigureNotify|0x80, func(b []byte) {
		le.PutUint32(b[4:], 1)
		le.PutUint32(b[8:], 2)
		le.PutUint16(b[16:], 0xfff6) // x = -10
		le.PutUint16(b[20:], 640)
		b[26] = 1
	}), le).(*ConfigureNotifyEvent)
	if cn.Event != 1 || cn.Window != 2 || cn.X != -10 || cn.Width != 640 || !cn.OverrideRedirect || !cn.SentByClient || cn.Sequence != 0x1234 {
		t.Errorf("ConfigureNotify = %+v", cn)
	}
	cm := decodeCore(mk(evClientMessage, func(b []byte) {
		b[1] = 32
		le.PutUint32(b[8:], 99)
		le.PutUint32(b[12:], 7)
		le.PutUint32(b[16:], 8)
	}), le).(*ClientMessageEvent)
	if w := cm.Words32(); cm.Type != 99 || w[0] != 7 || w[1] != 8 {
		t.Errorf("ClientMessage = %+v %v", cm, w)
	}
	// A big-endian server's format-32 payload is normalised.
	bcm := decodeCore(mk(evClientMessage, func(b []byte) { b[1] = 32; binary.BigEndian.PutUint32(b[12:], 7) }), binary.BigEndian).(*ClientMessageEvent)
	if bcm.Words32()[0] != 7 {
		t.Errorf("big-endian client message = %v", bcm.Words32())
	}
	if u, ok := decodeCore(mk(0x7e, func([]byte) {}), le).(*UnknownEvent); !ok || u.Code != 0x7e || len(u.Raw) != 32 {
		t.Errorf("unknown event = %+v", u)
	}
}

// DRI3GetSupportedModifiers: the request names the window, depth and bpp; the
// reply carries window modifiers and then screen modifiers at byte 32.
func TestGetSupportedModifiers(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff)
	dri := &DRI3{c: c, Info: ExtInfo{MajorOpcode: 131}, Major: 1, Minor: 2}
	served := make(chan struct{})
	defer func() { <-served }()
	go func() {
		defer close(served)
		major, minor, body, _ := srv.readRequest()
		if major != 131 || minor != dri3GetSupportedModifiers || len(body) != 8 ||
			binary.LittleEndian.Uint32(body[0:]) != 0x42 || body[4] != 24 || body[5] != 32 {
			t.Errorf("request = %d.%d % x", major, minor, body)
		}
		rest := make([]byte, 24, 24+24)
		binary.LittleEndian.PutUint32(rest[0:], 1)
		binary.LittleEndian.PutUint32(rest[4:], 2)
		for _, m := range []uint64{0, 0x0100000000000001, 0x0300000000000002} {
			rest = binary.LittleEndian.AppendUint64(rest, m)
		}
		srv.reply(srv.lastSeq(), 0, rest)
	}()
	m, err := dri.GetSupportedModifiers(testCtx(t), 0x42, 24, 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Window) != 1 || m.Window[0] != 0 || len(m.Screen) != 2 || m.Screen[0] != 0x0100000000000001 || m.Screen[1] != 0x0300000000000002 {
		t.Fatalf("modifiers = %+v", m)
	}
}

// A reply claiming more modifiers than it carries is an error, not a panic.
func TestGetSupportedModifiersLying(t *testing.T) {
	c, srv := startFake(t, 0x200000, 0x1fffff)
	dri := &DRI3{c: c, Info: ExtInfo{MajorOpcode: 131}, Major: 1, Minor: 2}
	served := make(chan struct{})
	defer func() { <-served }()
	go func() {
		defer close(served)
		srv.readRequest()
		rest := make([]byte, 24)
		binary.LittleEndian.PutUint32(rest[0:], 0xffffffff)
		binary.LittleEndian.PutUint32(rest[4:], 0xffffffff)
		srv.reply(srv.lastSeq(), 0, rest)
	}()
	if _, err := dri.GetSupportedModifiers(testCtx(t), 1, 24, 32); err == nil {
		t.Fatal("lying reply accepted")
	}
}
