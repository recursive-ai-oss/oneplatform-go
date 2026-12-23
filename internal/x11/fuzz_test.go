//go:build unix

package x11

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func FuzzParseXauthority(f *testing.F) {
	f.Add(AppendXauthority(nil, AuthEntry{Family: FamilyLocal, Address: []byte("host"), Number: "0", Name: "MIT-MAGIC-COOKIE-1", Data: make([]byte, 16)}))
	f.Add([]byte{})
	f.Add([]byte{1, 0, 0xff, 0xff})
	f.Fuzz(func(t *testing.T, b []byte) {
		es, err := ParseXauthority(bytes.NewReader(b))
		if err != nil {
			return
		}
		// What parses must re-encode to the same bytes.
		var out []byte
		for _, e := range es {
			out = AppendXauthority(out, e)
		}
		if !bytes.Equal(out, b) {
			t.Fatalf("round trip differs: % x vs % x", out, b)
		}
		for _, e := range es {
			matchAuth([]AuthEntry{e}, Display{Number: 0}, "h")
		}
	})
}

func FuzzParseDisplay(f *testing.F) {
	for _, s := range []string{":0", "host:1.2", "[::1]:3", "unix:4", "::", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if d, err := ParseDisplay(s); err == nil && (d.Number < 0 || d.Screen < 0 || d.Number > 0xffff) {
			t.Fatalf("out of range: %+v", d)
		}
	})
}

func FuzzParseSetup(f *testing.F) {
	f.Add(fakeSetupReply(0x200000, 0x1fffff))
	f.Add([]byte{0, 3, 11, 0, 0, 0, 1, 0, 'n', 'o', 'p', 0})
	f.Add([]byte{2, 0, 11, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, o := range []byteOrder{binary.LittleEndian, binary.BigEndian} {
			s, err := parseSetup(b, o)
			if err == nil && s == nil {
				t.Fatal("nil setup without error")
			}
		}
	})
}

// allExtConn is a Conn with every extension's decoders registered at
// distinct event bases, for decoder fuzzing and benchmarks.
func allExtConn(o byteOrder) *Conn {
	c := &Conn{o: o}
	c.extEvs = []*extEvents{
		{name: "MIT-SHM", major: 130, first: 64, count: 1, firstError: 150, errCount: 1, decode: decodeSHMEvent},
		{name: "RANDR", major: 131, first: 70, count: 2, firstError: 151, errCount: 5, decode: decodeRandREvent},
		{name: "XInputExtension", major: 132, ge: decodeXI2Event},
		{name: "Present", major: 133, ge: decodePresentEvent},
		{name: "XFIXES", major: 134, first: 80, count: 2, decode: decodeXFixesEvent},
		{name: "XKEYBOARD", major: 135, first: 90, count: 1, decode: decodeXKBEvent},
	}
	return c
}

func FuzzDecodeEvent(f *testing.F) {
	for code := byte(2); code < 36; code++ {
		b := make([]byte, 32)
		b[0] = code
		f.Add(b)
	}
	for _, major := range []byte{132, 133} {
		for evtype := byte(0); evtype < 25; evtype++ {
			b := make([]byte, 64)
			b[0], b[1], b[8] = 35, major, evtype
			b[4] = 8 // 32 more bytes
			f.Add(b)
		}
	}
	f.Add(append([]byte{90, 2}, make([]byte, 30)...))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 32 {
			b = append(b, make([]byte, 32-len(b))...)
		}
		if b[0] == 35 {
			// A generic event is 32 bytes plus 4 times the length field.
			n := min(int(binary.LittleEndian.Uint32(b[4:]))*4, 1<<12)
			if len(b) < 32+n {
				b = append(b, make([]byte, 32+n-len(b))...)
			}
			b = b[:32+n]
		} else {
			b = b[:32]
		}
		for _, o := range []byteOrder{binary.LittleEndian, binary.BigEndian} {
			c := allExtConn(o)
			if ev := c.decodeEvent(b); ev == nil {
				t.Fatal("decodeEvent returned nil")
			}
			c.annotateError(decodeError(b[:32], o))
		}
	})
}

// scriptedServer answers the setup, then every request with a reply built
// from data: the first byte is the reply's second header byte, the rest its
// body. It lets the typed reply decoders face arbitrary bytes.
func scriptedServer(rw io.ReadWriteCloser, data []byte) {
	defer rw.Close()
	hdr := make([]byte, 12)
	if _, err := io.ReadFull(rw, hdr); err != nil {
		return
	}
	rw.Write(fakeSetupReply(0x200000, 0x1fffff))
	var b1 byte
	body := data
	if len(data) > 0 {
		b1, body = data[0], data[1:]
	}
	if len(body) > 8192 {
		body = body[:8192]
	}
	if len(body) < 24 {
		body = append(append([]byte(nil), body...), make([]byte, 24-len(body))...)
	}
	body = append(append([]byte(nil), body...), make([]byte, pad4(len(body))-len(body))...)
	var seq uint16
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(rw, h); err != nil {
			return
		}
		words := int(binary.LittleEndian.Uint16(h[2:]))
		if words == 0 {
			ext := make([]byte, 4)
			if _, err := io.ReadFull(rw, ext); err != nil {
				return
			}
			words = int(binary.LittleEndian.Uint32(ext))
			words-- // the length counts the extension word, which is in place of one header word
			if _, err := io.CopyN(io.Discard, rw, int64(4*words-4)); err != nil {
				return
			}
		} else if _, err := io.CopyN(io.Discard, rw, int64(4*words-4)); err != nil {
			return
		}
		seq++
		out := []byte{1, b1, 0, 0, 0, 0, 0, 0}
		binary.LittleEndian.PutUint16(out[2:], seq)
		binary.LittleEndian.PutUint32(out[4:], uint32((len(body)-24)/4))
		if _, err := rw.Write(append(out, body...)); err != nil {
			return
		}
	}
}

// callEverything calls every request that has a reply once and discards
// the results; the point is that none may panic or hang.
func callEverything(c *Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	root := c.Setup().Screens[0].Root
	d := root.Drawable()
	if r, err := InitRender(ctx, c); err == nil {
		r.CreateCursor(1, root, make([]byte, 16), 2, 2, 0, 0)
	}
	if s, err := InitScreenSaver(ctx, c); err == nil {
		s.IdleTime(ctx, d)
	}
	c.GetWindowAttributes(ctx, root)
	c.GetGeometry(ctx, d)
	c.QueryTree(ctx, root)
	c.InternAtom(ctx, "x", false)
	c.GetAtomName(ctx, 1)
	c.GetProperty(ctx, root, 1, 0, 0, 100, false)
	c.ListProperties(ctx, root)
	c.GetSelectionOwner(ctx, 1)
	c.GrabPointer(ctx, root, true, 0, false, false, 0, 0, 0)
	c.GrabKeyboard(ctx, root, true, false, false, 0)
	c.QueryPointer(ctx, root)
	c.TranslateCoordinates(ctx, root, root, 0, 0)
	c.GetInputFocus(ctx)
	c.GetImage(ctx, ImageZPixmap, d, 0, 0, 1, 1, ^uint32(0))
	c.ListExtensions(ctx)
	c.GetKeyboardMapping(ctx, 8, 10)
	c.GetModifierMapping(ctx)
	c.QueryExtension(ctx, "FUZZ")
	shm := &SHM{c: c, Info: ExtInfo{MajorOpcode: 130}}
	shm.GetImage(ctx, d, 0, 0, 1, 1, ^uint32(0), ImageZPixmap, 1, 0)
	shm.CreateSegment(ctx, 1, 4096, false)
	rr := &RandR{c: c, Info: ExtInfo{MajorOpcode: 131}}
	rr.GetScreenResources(ctx, root, false)
	rr.GetOutputInfo(ctx, 1, 0)
	rr.GetCrtcInfo(ctx, 1, 0)
	rr.GetCrtcTransform(ctx, 1)
	rr.GetOutputPrimary(ctx, root)
	rr.GetScreenSizeRange(ctx, root)
	rr.GetMonitors(ctx, root, true)
	xi := &XInput2{c: c, Info: ExtInfo{MajorOpcode: 132}}
	xi.QueryDevice(ctx, 0)
	xi.QueryPointer(ctx, root, 2)
	xi.GetSelectedEvents(ctx, root)
	xk := &XKB{c: c, Info: ExtInfo{MajorOpcode: 135}}
	xk.GetState(ctx, XKBUseCoreKbd)
	xk.GetMap(ctx, XKBGetMapParams{})
	xk.PerClientFlags(ctx, XKBUseCoreKbd, 0, 0)
	pr := &Present{c: c, Info: ExtInfo{MajorOpcode: 133}}
	pr.QueryCapabilities(ctx, 1)
	dr := &DRI3{c: c, Info: ExtInfo{MajorOpcode: 136}}
	dr.GetSupportedModifiers(ctx, root, 24, 32)
	dr.BuffersFromPixmap(ctx, 1)
	dr.Open(ctx, d, 0)
	dr.BufferFromPixmap(ctx, 1)
	dr.FDFromFence(ctx, d, 1)
}

func FuzzReplyDecoders(f *testing.F) {
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{0xff}, 200))
	f.Add(bytes.Repeat([]byte{1}, 64))
	f.Add(append([]byte{2}, make([]byte, 100)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		cs, ss := net.Pipe()
		go scriptedServer(ss, data)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := Open(ctx, cs, WithMaxReply(1<<20))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer c.Close()
		callEverything(c)
	})
}
