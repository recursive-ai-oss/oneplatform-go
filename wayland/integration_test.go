//go:build linux

package wayland

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// These tests talk to a real compositor. They run when
// ONEPLATFORM_WAYLAND_SOCKET names the socket of a compositor started for the
// purpose (a headless or nested one, never a person's desktop), and skip
// otherwise.
func testConn(t *testing.T) *Conn {
	t.Helper()
	path := os.Getenv("ONEPLATFORM_WAYLAND_SOCKET")
	if path == "" {
		t.Skip("ONEPLATFORM_WAYLAND_SOCKET not set: no compositor to test against")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	opts := []Option{WithDisplay(path)}
	if os.Getenv("ONEPLATFORM_WAYLAND_TRACE") != "" {
		opts = append(opts, WithTrace(os.Stderr))
	}
	c, err := Connect(ctx, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// pump dispatches until cond holds or the deadline passes.
func pump(t *testing.T, c *Conn, what string, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for !cond() {
		if err := c.Dispatch(ctx); err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
	}
}

func TestCompositorWindow(t *testing.T) {
	c := testConn(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	reg, globals, err := c.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d globals", len(globals))
	bind := func(iface string) Global {
		g, ok := Find(globals, iface)
		if !ok {
			t.Skipf("compositor has no %s", iface)
		}
		return g
	}
	gComp, gShm, gWm := bind("wl_compositor"), bind("wl_shm"), bind("xdg_wm_base")
	comp, err := Bind[Compositor](reg, gComp, 4)
	if err != nil {
		t.Fatal(err)
	}
	shm, err := Bind[Shm](reg, gShm, 1)
	if err != nil {
		t.Fatal(err)
	}
	wm, err := Bind[XdgWmBase](reg, gWm, 0)
	if err != nil {
		t.Fatal(err)
	}
	wm.OnPing(wm.Pong)
	argb := false
	shm.OnFormat(func(f ShmFormat) { argb = argb || f == ShmFormatArgb8888 })

	surface := comp.CreateSurface()
	xs := wm.GetXdgSurface(surface)
	top := xs.GetToplevel()
	top.SetTitle("wire test")
	top.SetAppID("org.example.wiretest")
	var w, h int32
	configured := false
	top.OnConfigure(func(width, height int32, _ []byte) { w, h = width, height })
	xs.OnConfigure(func(serial uint32) { xs.AckConfigure(serial); configured = true })
	surface.Commit() // xdg-shell: the first commit has no buffer and asks for a configure
	pump(t, c, "xdg_surface.configure", func() bool { return configured })
	if !argb {
		if err := c.Roundtrip(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !argb {
		t.Fatal("wl_shm did not announce ARGB8888")
	}
	if w <= 0 {
		w = 200
	}
	if h <= 0 {
		h = 120
	}

	pool, err := NewMappedPool(shm, int(w*h*4))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(pool.Data()); i += 4 {
		copy(pool.Data()[i:], []byte{0x30, 0x60, 0xc0, 0xff}) // BGRA
	}
	buf, err := pool.Buffer(0, w, h, w*4, ShmFormatArgb8888)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	buf.OnRelease(func() { released = true })
	frame := surface.Frame()
	framed := false
	frame.OnDone(func(uint32) { framed = true })
	surface.Attach(buf, 0, 0)
	surface.DamageBuffer(0, 0, w, h)
	surface.Commit()
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatalf("after commit: %v", err)
	}
	pump(t, c, "frame callback", func() bool { return framed })
	_ = released // a compositor may hold the buffer for scanout; only errors matter

	// A second frame with new contents: still no protocol error.
	copy(pool.Data(), bytes.Repeat([]byte{0xff, 0, 0, 0xff}, 8))
	surface.DamageBuffer(0, 0, 8, 1)
	surface.Commit()
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}

	// Tear down in protocol order and confirm the compositor agrees.
	top.Destroy()
	xs.Destroy()
	surface.Destroy()
	buf.Destroy()
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatalf("after teardown: %v", err)
	}
	if err := c.Err(); err != nil {
		t.Fatalf("connection error: %v", err)
	}
}

func TestCompositorKeymapFD(t *testing.T) {
	c := testConn(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reg, globals, err := c.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := Find(globals, "wl_seat")
	if !ok {
		t.Skip("no wl_seat")
	}
	seat, err := Bind[Seat](reg, g, 7)
	if err != nil {
		t.Fatal(err)
	}
	var caps SeatCapability
	seat.OnCapabilities(func(v SeatCapability) { caps = v })
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	if caps&SeatCapabilityKeyboard == 0 {
		t.Skip("seat has no keyboard")
	}
	kb := seat.GetKeyboard()
	var keymap []byte
	kb.OnKeymap(func(format KeyboardKeymapFormat, fd *os.File, size uint32) {
		defer fd.Close()
		if format != KeyboardKeymapFormatXkbV1 {
			t.Errorf("format %d", format)
		}
		if size == 0 || size > 1<<24 {
			t.Errorf("size %d", size)
			return
		}
		keymap = make([]byte, size)
		if _, err := fd.ReadAt(keymap, 0); err != nil {
			t.Error(err)
		}
	})
	pump(t, c, "wl_keyboard.keymap", func() bool { return keymap != nil })
	if !bytes.Contains(keymap, []byte("xkb_keymap")) {
		t.Fatalf("keymap does not look like XKB text: %.60q", keymap)
	}
	kb.Release()
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCompositorDecoration(t *testing.T) {
	c := testConn(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reg, globals, err := c.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gc, ok1 := Find(globals, "wl_compositor")
	gw, ok2 := Find(globals, "xdg_wm_base")
	gd, ok3 := Find(globals, "zxdg_decoration_manager_v1")
	if !ok1 || !ok2 || !ok3 {
		t.Skip("compositor lacks xdg-decoration")
	}
	comp, _ := Bind[Compositor](reg, gc, 4)
	wm, _ := Bind[XdgWmBase](reg, gw, 0)
	dm, _ := Bind[ZxdgDecorationManagerV1](reg, gd, 0)
	surface := comp.CreateSurface()
	xs := wm.GetXdgSurface(surface)
	top := xs.GetToplevel()
	deco := dm.GetToplevelDecoration(top)
	var mode ZxdgToplevelDecorationV1Mode
	deco.OnConfigure(func(m ZxdgToplevelDecorationV1Mode) { mode = m })
	xs.OnConfigure(func(serial uint32) { xs.AckConfigure(serial) })
	deco.SetMode(ZxdgToplevelDecorationV1ModeServerSide)
	surface.Commit()
	pump(t, c, "decoration configure", func() bool { return mode != 0 })
	t.Logf("decoration mode %d", mode)
	deco.Destroy()
	top.Destroy()
	xs.Destroy()
	surface.Destroy()
	if err := c.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCompositorProtocolError(t *testing.T) {
	c := testConn(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reg, globals, err := c.Registry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, ok := Find(globals, "wl_compositor")
	if !ok {
		t.Skip("no wl_compositor")
	}
	comp, _ := Bind[Compositor](reg, g, 4)
	surface := comp.CreateSurface()
	surface.SetBufferScale(-3) // wl_surface.error invalid_scale
	err = c.Roundtrip(ctx)
	var pe *ProtocolError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want a protocol error", err)
	}
	if pe.Interface != "wl_surface" || pe.ObjectID != surface.ID() || pe.Code != uint32(SurfaceErrorInvalidScale) {
		t.Fatalf("error = %+v", pe)
	}
	if c.Err() == nil {
		t.Fatal("connection still usable after a fatal protocol error")
	}
}
