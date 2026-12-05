//go:build linux

package wayland

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func newPair(t testing.TB) (*Conn, *net.UnixConn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cs [2]*net.UnixConn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "pair")
		nc, err := net.FileConn(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		cs[i] = nc.(*net.UnixConn)
	}
	c := NewConn(cs[0])
	t.Cleanup(func() { c.Close(); cs[1].Close() })
	return c, cs[1]
}

// build makes a wire message from words; strings and byte slices are encoded
// the way the format defines, independently of the library's encoder.
func build(id uint32, op uint16, args ...any) []byte {
	var body []byte
	u32 := func(v uint32) { body = order.AppendUint32(body, v) }
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			u32(v)
		case int32:
			u32(uint32(v))
		case string:
			u32(uint32(len(v) + 1))
			body = append(body, v...)
			body = append(body, 0)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		case []byte:
			u32(uint32(len(v)))
			body = append(body, v...)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		default:
			panic("build: bad arg")
		}
	}
	m := order.AppendUint32(nil, id)
	m = order.AppendUint32(m, uint32(8+len(body))<<16|uint32(op))
	return append(m, body...)
}

func send(t testing.TB, s *net.UnixConn, msg []byte, fds ...int) {
	t.Helper()
	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}
	if _, _, err := s.WriteMsgUnix(msg, oob, nil); err != nil {
		t.Fatal(err)
	}
}

func readN(t testing.TB, s *net.UnixConn, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	s.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(s, b); err != nil {
		t.Fatal(err)
	}
	return b
}

func dispatch(t testing.TB, c *Conn) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Dispatch(ctx)
}

func TestRequestEncoding(t *testing.T) {
	c, s := newPair(t)
	c.Display().Sync()
	got := readN(t, s, 12)
	if want := build(1, 0, uint32(2)); string(got) != string(want) {
		t.Fatalf("sync = %x, want %x", got, want)
	}
	reg := c.Display().GetRegistry()
	if reg.ID() != 3 {
		t.Fatalf("registry id %d, want 3", reg.ID())
	}
	readN(t, s, 12)
	comp, err := Bind[Compositor](reg, Global{Name: 7, Interface: "wl_compositor", Version: 6}, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := build(3, 0, uint32(7), "wl_compositor", uint32(4), uint32(4))
	if got := readN(t, s, len(want)); string(got) != string(want) {
		t.Fatalf("bind = %x, want %x", got, want)
	}
	if comp.Version() != 4 || comp.Interface() != "wl_compositor" {
		t.Fatalf("bound %s v%d", comp.Interface(), comp.Version())
	}
	// A typed new_id child inherits the parent's version.
	surf := comp.CreateSurface()
	if surf.Version() != 4 || surf.ID() != 5 {
		t.Fatalf("surface v%d id %d", surf.Version(), surf.ID())
	}
	if got, want := readN(t, s, 12), build(4, 0, uint32(5)); string(got) != string(want) {
		t.Fatalf("create_surface = %x, want %x", got, want)
	}
}

func TestBindWrongInterface(t *testing.T) {
	c, _ := newPair(t)
	reg := c.Display().GetRegistry()
	if _, err := Bind[Shm](reg, Global{Name: 1, Interface: "wl_compositor", Version: 1}, 0); err == nil {
		t.Fatal("bound a compositor global as wl_shm")
	}
}

func cat(ms ...[]byte) []byte {
	var out []byte
	for _, m := range ms {
		out = append(out, m...)
	}
	return out
}

func TestRegistryAndRoundtrip(t *testing.T) {
	c, s := newPair(t)
	go func() {
		readN(t, s, 12) // get_registry -> 2
		readN(t, s, 12) // sync -> 3
		send(t, s, cat(
			build(2, 0, uint32(1), "wl_compositor", uint32(6)),
			build(2, 0, uint32(2), "wl_shm", uint32(1)),
			build(3, 0, uint32(99)), // callback.done
			build(1, 1, uint32(3)),  // display.delete_id
		))
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, globals, err := c.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Global{{1, "wl_compositor", 6}, {2, "wl_shm", 1}}
	if len(globals) != 2 || globals[0] != want[0] || globals[1] != want[1] {
		t.Fatalf("globals = %+v", globals)
	}
	if g, ok := Find(globals, "wl_shm"); !ok || g.Name != 2 {
		t.Fatalf("Find = %+v %v", g, ok)
	}
}

func TestDeleteIDReuse(t *testing.T) {
	c, s := newPair(t)
	cb := c.Display().Sync() // id 2
	readN(t, s, 12)
	done := false
	cb.OnDone(func(uint32) { done = true })
	send(t, s, cat(build(2, 0, uint32(1)), build(1, 1, uint32(2))))
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	if !done {
		t.Fatal("done not delivered")
	}
	if next := c.Display().Sync(); next.ID() != 2 {
		t.Fatalf("id after delete_id = %d, want reuse of 2", next.ID())
	}
}

func TestProtocolError(t *testing.T) {
	c, s := newPair(t)
	c.Display().Sync()
	send(t, s, build(1, 0, uint32(2), uint32(3), "boom")) // display.error(object 2, code 3)
	err := dispatch(t, c)
	var pe *ProtocolError
	if !errors.As(err, &pe) || pe.Code != 3 || pe.Message != "boom" || pe.Interface != "wl_callback" || pe.ObjectID != 2 {
		t.Fatalf("err = %v", err)
	}
	if again := dispatch(t, c); !errors.As(again, &pe) {
		t.Fatalf("second Dispatch = %v, want the sticky protocol error", again)
	}
	if !errors.As(c.Err(), &pe) {
		t.Fatalf("Err = %v", c.Err())
	}
}

func TestMalformedInput(t *testing.T) {
	cases := []struct {
		name string
		msg  []byte
	}{
		{"size below header", cat(order.AppendUint32(nil, 1), order.AppendUint32(nil, 4<<16))},
		{"size not a multiple of 4", cat(order.AppendUint32(nil, 1), order.AppendUint32(nil, 10<<16), []byte{0, 0})},
		{"unknown object", build(77, 0)},
		{"unknown opcode", build(1, 9)},
		{"truncated args", build(1, 0, uint32(1))},
		{"trailing bytes", build(1, 1, uint32(1), uint32(2))},
		{"unterminated string", cat(order.AppendUint32(nil, 1), order.AppendUint32(nil, 20<<16), order.AppendUint32(nil, 1), order.AppendUint32(nil, 2), order.AppendUint32(nil, 4), []byte("abcd"))},
		{"string longer than message", cat(order.AppendUint32(nil, 1), order.AppendUint32(nil, 20<<16), order.AppendUint32(nil, 1), order.AppendUint32(nil, 2), order.AppendUint32(nil, 100))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, s := newPair(t)
			send(t, s, tc.msg)
			if err := dispatch(t, c); !errors.Is(err, ErrMalformed) {
				// The truncated case leaves a partial frame: complete it by closing.
				s.Close()
				err = dispatch(t, c)
				if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrDisconnected) {
					t.Fatalf("err = %v", err)
				}
			}
		})
	}
}

func TestFDsReceived(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	kb, err := Bind[Keyboard](reg, Global{1, "wl_keyboard", 1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var content string
	var size uint32
	kb.OnKeymap(func(format KeyboardKeymapFormat, f *os.File, sz uint32) {
		defer f.Close()
		b := make([]byte, sz)
		f.ReadAt(b, 0)
		content, size = string(b), sz
		if format != KeyboardKeymapFormatXkbV1 {
			t.Errorf("format %d", format)
		}
	})
	tmp, _ := os.CreateTemp(t.TempDir(), "km")
	tmp.WriteString("xkb_keymap {}")
	send(t, s, build(kb.ID(), 0, uint32(1), uint32(13)), int(tmp.Fd()))
	tmp.Close()
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	if content != "xkb_keymap {}" || size != 13 {
		t.Fatalf("keymap %q size %d", content, size)
	}
}

func TestFDEventWithoutFDIsMalformed(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	kb, _ := Bind[Keyboard](reg, Global{1, "wl_keyboard", 1}, 0)
	send(t, s, build(kb.ID(), 0, uint32(1), uint32(13)))
	if err := dispatch(t, c); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v", err)
	}
}

func TestFDFlood(t *testing.T) {
	c, s := newPair(t)
	// Messages that never claim their descriptors must not pile up.
	fd, _ := os.Open("/dev/null")
	defer fd.Close()
	fds := make([]int, 200)
	for i := range fds {
		fds[i] = int(fd.Fd())
	}
	var err error
	for i := 0; i < 3 && err == nil; i++ {
		send(t, s, build(1, 1, uint32(5)), fds...) // delete_id with 200 stray descriptors
		err = dispatch(t, c)
	}
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed after the queue limit", err)
	}
}

func TestSendingFDs(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	readN(t, s, 12)
	shm, err := Bind[Shm](reg, Global{1, "wl_shm", 1}, 0)
	if err != nil {
		t.Fatal(err)
	}
	readN(t, s, len(build(2, 0, uint32(1), "wl_shm", uint32(1), uint32(3))))
	f, _ := os.Open("/dev/null")
	defer f.Close()
	pool := shm.CreatePool(f, 4096)
	buf := make([]byte, 16)
	oob := make([]byte, syscall.CmsgSpace(4))
	s.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, oobn, _, _, err := s.ReadMsgUnix(buf, oob)
	if err != nil || n != 16 {
		t.Fatalf("read %d %v", n, err)
	}
	msgs, _ := syscall.ParseSocketControlMessage(oob[:oobn])
	if len(msgs) != 1 {
		t.Fatalf("no control message")
	}
	got, err := syscall.ParseUnixRights(&msgs[0])
	if err != nil || len(got) != 1 {
		t.Fatalf("rights %v %v", got, err)
	}
	syscall.Close(got[0])
	if want := build(shm.ID(), 0, uint32(pool.ID()), uint32(4096)); string(buf) != string(want) {
		t.Fatalf("create_pool = %x, want %x", buf, want)
	}
}

func TestDisconnect(t *testing.T) {
	c, s := newPair(t)
	s.Close()
	err := dispatch(t, c)
	if !errors.Is(err, ErrDisconnected) || !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v", err)
	}
}

func TestContextCancelKeepsConnection(t *testing.T) {
	c, s := newPair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := c.Dispatch(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if c.Err() != nil {
		t.Fatalf("connection failed: %v", c.Err())
	}
	c.Display().Sync()
	readN(t, s, 12)
	send(t, s, build(2, 0, uint32(1)))
	if err := dispatch(t, c); err != nil {
		t.Fatalf("after cancel: %v", err)
	}
}

func TestCloseUnblocksDispatch(t *testing.T) {
	c, _ := newPair(t)
	errc := make(chan error, 1)
	go func() { errc <- c.Dispatch(context.Background()) }()
	time.Sleep(20 * time.Millisecond)
	c.Close()
	select {
	case err := <-errc:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Dispatch still blocked after Close")
	}
	c.Close() // idempotent
}

func TestVersionError(t *testing.T) {
	c, _ := newPair(t)
	reg := c.Display().GetRegistry()
	surf, _ := Bind[Surface](reg, Global{1, "wl_surface", 6}, 1)
	surf.Offset(1, 1) // since 5
	var ve *VersionError
	if !errors.As(c.Err(), &ve) || ve.Need != 5 || ve.Have != 1 {
		t.Fatalf("Err = %v", c.Err())
	}
}

func TestMessageTooLarge(t *testing.T) {
	c, _ := newPair(t)
	reg := c.Display().GetRegistry()
	xs, _ := Bind[XdgToplevel](reg, Global{1, "xdg_toplevel", 6}, 0)
	xs.SetTitle(strings.Repeat("x", 70000))
	if !errors.Is(c.Err(), ErrMessageTooLarge) {
		t.Fatalf("Err = %v", c.Err())
	}
}

func TestServerNewID(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	dd, _ := Bind[DataDevice](reg, Global{1, "wl_data_device", 3}, 0)
	var offer *DataOffer
	dd.OnDataOffer(func(id *DataOffer) { offer = id })
	send(t, s, build(dd.ID(), 0, uint32(serverIDBase)))
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	if offer == nil || offer.ID() != serverIDBase || offer.Version() != 3 {
		t.Fatalf("offer = %+v", offer)
	}
	// Events for the new object route to it.
	var mime string
	offer.OnOffer(func(m string) { mime = m })
	send(t, s, build(serverIDBase, 0, "text/plain"))
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	if mime != "text/plain" {
		t.Fatalf("mime %q", mime)
	}
	// A client-range id in new_id, or a live id reused, is malformed.
	send(t, s, build(dd.ID(), 0, uint32(serverIDBase)))
	if err := dispatch(t, c); !errors.Is(err, ErrMalformed) {
		t.Fatalf("reused id: %v", err)
	}
}

func TestServerNewIDInClientRange(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	dd, _ := Bind[DataDevice](reg, Global{1, "wl_data_device", 3}, 0)
	send(t, s, build(dd.ID(), 0, uint32(9)))
	if err := dispatch(t, c); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v", err)
	}
}

func TestDestroyedObjectDropsEvents(t *testing.T) {
	c, s := newPair(t)
	reg := c.Display().GetRegistry()
	kb, _ := Bind[Keyboard](reg, Global{1, "wl_keyboard", 3}, 0)
	got := 0
	kb.OnModifiers(func(uint32, uint32, uint32, uint32, uint32) { got++ })
	kb.Release()
	// An event that was already in flight when the client destroyed it.
	send(t, s, build(kb.ID(), 4, uint32(1), uint32(0), uint32(0), uint32(0), uint32(0)))
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Fatal("handler ran on a destroyed object")
	}
}

func TestFixed(t *testing.T) {
	for _, f := range []float64{0, 1, -1, 1.5, -2.25, 100.00390625} {
		if got := FixedFromFloat(f).Float64(); got != f {
			t.Errorf("%v -> %v", f, got)
		}
	}
	if FixedFromFloat(1e12) != 1<<31-1 || FixedFromFloat(-1e12) != -1<<31 {
		t.Error("no saturation")
	}
	if FixedFromInt(-7).Int() != -7 || FixedFromInt(1<<30) != 1<<31-1 {
		t.Error("FixedFromInt")
	}
}

func TestTrace(t *testing.T) {
	c, s := newPair(t)
	var log strings.Builder
	c.trace = &log
	c.Display().Sync()
	readN(t, s, 12)
	send(t, s, cat(build(2, 0, uint32(1)), build(1, 1, uint32(2))))
	if err := dispatch(t, c); err != nil {
		t.Fatal(err)
	}
	want := "-> wl_display@1.sync (12 bytes)\n<- wl_callback@2.done (12 bytes)\n<- wl_display@1.delete_id (12 bytes)\n"
	if log.String() != want {
		t.Fatalf("trace:\n%s\nwant:\n%s", log.String(), want)
	}
}

// No vendored request takes an array or an untyped object, but the encoder
// must handle them for protocols that do.
func TestEncoderArrayAndObject(t *testing.T) {
	c := NewConn(nil)
	surf := newProxy[Surface](c, 6)
	c.allocate(surf)
	e := surf.begin(0, 1)
	e.array([]byte{1, 2, 3, 4, 5})
	e.object(surf)
	e.object(nil)
	e.strN("", true)
	e.strN("ab", true)
	if err := e.finish(); err != nil {
		t.Fatal(err)
	}
	c.wmu.Unlock()
	want := build(surf.ID(), 0, []byte{1, 2, 3, 4, 5}, uint32(surf.ID()), uint32(0), uint32(0), "ab")
	if string(e.buf) != string(want) {
		t.Fatalf("encoded %x, want %x", e.buf, want)
	}
}
