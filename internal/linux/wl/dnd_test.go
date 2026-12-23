//go:build linux

package wl

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/internal/testbus"
	"recursiveai.org/go/oneplatform/internal/wayland"
)

const dragOfferID = 0xff000000

// dragCompositor speaks just enough of the server side of the protocol to
// drive wl_data_device: it records the requests made on the drag's offer.
type dragCompositor struct {
	noDDM    bool // offers no wl_data_device_manager
	t        *testing.T
	mu       sync.Mutex // guards writes and ids
	c        *net.UnixConn
	ids      map[uint32]string
	surface  uint32
	device   uint32
	pointer  uint32
	source   uint32
	requests chan string

	// scale, when set, offers fractional scaling and layer-shell, and answers
	// a surface's first commit with a configure. It is in 120ths.
	scale    uint32
	late     bool // hold the scale back until sendScale
	fraction uint32
	icons    bool                 // offer xdg-toplevel-icon
	roles    map[uint32]*testRole // by wl_surface
}

type testRole struct {
	xdg, top, layer uint32
	w, h            uint32
	configured      bool
}

func word(b []byte, v ...uint32) []byte {
	for _, x := range v {
		b = binary.NativeEndian.AppendUint32(b, x)
	}
	return b
}

func str(b []byte, s string) []byte {
	b = word(b, uint32(len(s)+1))
	b = append(append(b, s...), 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

func readStr(b []byte) (string, []byte) {
	n := int(binary.NativeEndian.Uint32(b))
	if n == 0 {
		return "", b[4:]
	}
	return string(b[4 : 4+n-1]), b[4+(n+3)&^3:]
}

func (s *dragCompositor) event(id uint32, op uint16, args []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := word(nil, id, uint32(8+len(args))<<16|uint32(op))
	if _, err := s.c.Write(append(msg, args...)); err != nil {
		s.t.Log(err)
	}
}

func (s *dragCompositor) serve() {
	var buf []byte
	var fds []int
	globals := []struct {
		iface   string
		version uint32
	}{{"wl_compositor", 6}, {"wl_shm", 1}, {"xdg_wm_base", 6}, {"wl_seat", 7}, {"wl_data_device_manager", 3}, {"xdg_activation_v1", 1}}
	s.ids[1] = "wl_display"
	if s.noDDM {
		globals = slices.Delete(globals, 4, 5)
	}
	if s.icons {
		g := globals[0]
		g.iface, g.version = "xdg_toplevel_icon_manager_v1", 1
		globals = append(globals, g)
	}
	if s.scale != 0 {
		s.roles = map[uint32]*testRole{}
		for _, i := range []string{"wp_fractional_scale_manager_v1", "wp_viewporter", "zwlr_layer_shell_v1"} {
			g := globals[0]
			g.iface, g.version = i, 1
			if i == "zwlr_layer_shell_v1" {
				g.version = 4
			}
			globals = append(globals, g)
		}
	}
	for {
		chunk, oob := make([]byte, 4096), make([]byte, 1024)
		n, on, _, _, err := s.c.ReadMsgUnix(chunk, oob)
		if err != nil || n == 0 {
			return
		}
		if msgs, err := syscall.ParseSocketControlMessage(oob[:on]); err == nil {
			for _, m := range msgs {
				if got, err := syscall.ParseUnixRights(&m); err == nil {
					fds = append(fds, got...)
				}
			}
		}
		buf = append(buf, chunk[:n]...)
		for len(buf) >= 8 {
			id, head := binary.NativeEndian.Uint32(buf), binary.NativeEndian.Uint32(buf[4:])
			size, op := int(head>>16), head&0xffff
			if len(buf) < size || size < 8 {
				break
			}
			arg := buf[8:size]
			u := func(i int) uint32 { return binary.NativeEndian.Uint32(arg[4*i:]) }
			if s.scale != 0 && s.scaled(s.ids[id], id, op, arg) {
				buf = buf[size:]
				continue
			}
			switch iface := s.ids[id]; {
			case iface == "wl_display" && op == 0: // sync
				s.event(u(0), 0, word(nil, 0))
				s.event(1, 1, word(nil, u(0))) // delete_id
			case iface == "wl_display" && op == 1:
				s.ids[u(0)] = "wl_registry"
				for i, g := range globals {
					s.event(u(0), 0, word(str(word(nil, uint32(i+1)), g.iface), g.version))
				}
			case iface == "wl_registry":
				name, rest := readStr(arg[4:])
				s.ids[binary.NativeEndian.Uint32(rest[4:])] = name
				if name == "wl_seat" {
					s.event(binary.NativeEndian.Uint32(rest[4:]), 0, word(nil, 1)) // a pointer
				}
				if name == "wl_shm" {
					s.event(binary.NativeEndian.Uint32(rest[4:]), 0, word(nil, 0)) // ARGB8888
				}
			case iface == "wl_compositor" && op == 0:
				s.ids[u(0)] = "wl_surface"
				s.mu.Lock()
				s.surface = u(0)
				s.mu.Unlock()
			case iface == "xdg_activation_v1" && op == 1:
				s.ids[u(0)] = "xdg_activation_token_v1"
			case iface == "xdg_activation_token_v1" && op == 1:
				app, _ := readStr(arg)
				s.requests <- "token app " + app
			case iface == "xdg_activation_token_v1" && op == 2:
				s.requests <- fmt.Sprintf("token surface %d", u(0))
			case iface == "xdg_toplevel_icon_manager_v1" && op == 1:
				s.ids[u(0)] = "xdg_toplevel_icon_v1"
			case iface == "xdg_toplevel_icon_manager_v1" && op == 2:
				s.requests <- "set_icon"
			case iface == "xdg_toplevel_icon_v1":
				switch op {
				case 0:
					s.requests <- "icon destroyed"
				case 1:
					name, _ := readStr(arg)
					s.requests <- "icon name " + name
				case 2:
					s.requests <- fmt.Sprintf("icon buffer scale %d", u(1))
				}
			case iface == "wl_seat" && op == 0:
				s.mu.Lock()
				s.pointer = u(0)
				s.mu.Unlock()
			case iface == "wl_data_device_manager" && op == 0:
				s.ids[u(0)] = "wl_data_source"
				s.mu.Lock()
				s.source = u(0)
				s.mu.Unlock()
			case iface == "wl_data_source":
				switch op {
				case 0:
					mime, _ := readStr(arg)
					s.requests <- "offer " + mime
				case 1:
					s.requests <- "destroy source"
				case 2:
					s.requests <- fmt.Sprintf("source actions %d", u(0))
				}
			case iface == "wl_data_device" && op == 0:
				s.requests <- fmt.Sprintf("start_drag serial %d", u(3))
				if u(2) != 0 {
					s.requests <- "with a picture"
				}
			case iface == "wl_data_device_manager" && op == 1:
				s.ids[u(0)] = "wl_data_device"
				s.mu.Lock()
				s.device = u(0)
				s.mu.Unlock()
			case id == dragOfferID:
				switch op {
				case 0:
					mime, _ := readStr(arg[4:])
					s.requests <- fmt.Sprintf("accept %d %q", u(0), mime)
				case 1:
					mime, _ := readStr(arg)
					if len(fds) > 0 {
						f := os.NewFile(uintptr(fds[0]), "drag")
						fds = fds[1:]
						f.WriteString("data of " + mime)
						f.Close()
					}
					s.requests <- "receive " + mime
				case 2:
					s.requests <- "destroy"
				case 3:
					s.requests <- "finish"
				case 4:
					s.requests <- fmt.Sprintf("set_actions %d %d", u(0), u(1))
				}
			}
			buf = buf[size:]
		}
	}
}

func dragDisplay(t *testing.T) (*dragCompositor, *Display, *Window, context.Context) {
	s, d, ctx := testServer(t, &dragCompositor{})
	w, err := d.NewToplevel(Config{})
	if err != nil {
		t.Fatal(err)
	}
	return s, d, w, ctx
}

func testServer(t *testing.T, s *dragCompositor) (*dragCompositor, *Display, context.Context) {
	path := filepath.Join(testbus.SocketDir(t), "w")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s.t, s.ids, s.requests = t, map[uint32]string{}, make(chan string, 64)
	ready := make(chan struct{})
	go func() {
		c, err := l.AcceptUnix()
		if err != nil {
			return
		}
		s.c = c
		close(ready)
		s.serve()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	d, err := Open(ctx, WithConnectOptions(wayland.WithDisplay(path)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	<-ready
	return s, d, ctx
}

func (s *dragCompositor) expect(t *testing.T, ctx context.Context, want ...string) {
	t.Helper()
	for _, w := range want {
		select {
		case got := <-s.requests:
			if got != w {
				t.Fatalf("request %q, want %q", got, w)
			}
		case <-ctx.Done():
			t.Fatal("no request, want " + w)
		}
	}
}

func TestDragOntoSurface(t *testing.T) {
	s, d, w, ctx := dragDisplay(t)
	if !w.SetAcceptDrops(true) {
		t.Fatal("no drops")
	}
	var events []DragEvent
	w.SetHandler(func(e Event) {
		if e, ok := e.(DragEvent); ok {
			events = append(events, e)
		}
	})
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	surface, device := s.surface, s.device
	s.mu.Unlock()
	enter := func(serial uint32) {
		s.event(device, 0, word(nil, dragOfferID))
		s.event(dragOfferID, 0, str(nil, "text/uri-list"))
		s.event(dragOfferID, 1, word(nil, 3)) // copy and move
		s.event(device, 1, word(nil, serial, surface, 10*256, 20*256, dragOfferID))
	}
	step := func(n int) {
		for len(events) < n {
			if err := d.Step(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	expect := func(want ...string) {
		t.Helper()
		s.expect(t, ctx, want...)
	}

	enter(7)
	step(1)
	g := events[0].Drag
	if events[0].Kind != DragEnter || !slices.Equal(g.Formats(), []string{"text/uri-list"}) || g.Actions() != 3 {
		t.Fatalf("%+v %v %v", events[0], g.Formats(), g.Actions())
	}
	expect(`accept 7 ""`, "set_actions 0 0")
	g.Answer(wayland.DataDeviceManagerDndActionCopy, "text/uri-list")
	expect(`accept 7 "text/uri-list"`, "set_actions 1 1")
	s.event(dragOfferID, 2, word(nil, 1)) // the negotiated action
	s.event(device, 3, word(nil, 0, 30*256, 40*256))
	s.event(device, 4, nil) // drop
	s.event(device, 2, nil) // and the leave that follows it
	step(3)
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[1].Kind != DragMotion || events[2].Kind != DragDrop || events[2].X-events[1].X != 0 {
		t.Fatalf("%+v", events)
	}
	if b, err := g.Read("text/uri-list", 100); err != nil || string(b) != "data of text/uri-list" {
		t.Fatalf("%q %v", b, err)
	}
	g.Finish(true)
	expect("receive text/uri-list", "finish", "destroy")

	events = nil
	enter(8)
	s.event(device, 2, nil)
	step(2)
	if events[1].Kind != DragLeave {
		t.Fatalf("%+v", events)
	}
	expect(`accept 8 ""`, "set_actions 0 0", "destroy")
}

func TestDragFromSurface(t *testing.T) {
	s, d, w, ctx := dragDisplay(t)
	s.mu.Lock()
	surface, pointer := s.surface, s.pointer
	s.mu.Unlock()
	var ended []wayland.DataDeviceManagerDndAction
	start := func() bool {
		return w.StartDrag(map[string][]byte{"text/plain": []byte("out")}, 3, func(a wayland.DataDeviceManagerDndAction) { ended = append(ended, a) })
	}
	if start() {
		t.Fatal("a drag started with nothing pressed")
	}
	s.event(pointer, 0, word(nil, 1, surface, 0, 0)) // enter
	s.event(pointer, 3, word(nil, 42, 0, 0x110, 1))  // left button down
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	if !start() {
		t.Fatal("no drag")
	}
	s.expect(t, ctx, "offer text/plain", "source actions 3", "start_drag serial 42")
	s.mu.Lock()
	source := s.source
	s.mu.Unlock()
	r, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s.mu.Lock()
	msg := str(nil, "text/plain")
	_, _, err = s.c.WriteMsgUnix(append(word(nil, source, uint32(8+len(msg))<<16|1), msg...), syscall.UnixRights(int(wr.Fd())), nil)
	s.mu.Unlock()
	wr.Close()
	if err != nil {
		t.Fatal(err)
	}
	s.event(source, 5, word(nil, 2)) // the target moves
	s.event(source, 4, nil)          // and has finished
	for len(ended) == 0 {
		if err := d.Step(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "out" || ended[0] != wayland.DataDeviceManagerDndActionMove {
		t.Fatalf("%q %v %v", b, err, ended)
	}
	s.expect(t, ctx, "destroy source")

	// Cancelling destroys the source and ends once.
	if !start() {
		t.Fatal("no second drag")
	}
	s.expect(t, ctx, "offer text/plain", "source actions 3", "start_drag serial 42")
	w.CancelDrag()
	w.CancelDrag()
	s.expect(t, ctx, "destroy source")
	if len(ended) != 2 || ended[1] != 0 {
		t.Fatal(ended)
	}
}

func word32(b []byte, i int) uint32 { return binary.NativeEndian.Uint32(b[4*i:]) }

func TestNoDataDeviceManager(t *testing.T) {
	_, d, _ := testServer(t, &dragCompositor{noDDM: true})
	w, err := d.NewToplevel(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if w.CanStartDrag() || w.CanAcceptDrops() || w.SetAcceptDrops(true) || !w.SetAcceptDrops(false) {
		t.Error("drag and drop without a data device manager")
	}
}
