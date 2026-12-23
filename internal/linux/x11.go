//go:build linux

// Package linux holds the Linux backends: X11 over the X protocol on its
// socket, and (in other files) Wayland. Both register with package backend.
package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/xcursor"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

func init() { backend.Register(backend.X11, newX11) }

// x11Backend is one connection to an X server.
type x11Backend struct {
	cfg  backend.Config
	c    *x11.Conn
	scr  *x11.Screen
	root x11.Window
	disp int

	shm     *x11.SHM
	xi      *x11.XInput2
	xfixes  *x11.XFixes
	render  *x11.Render
	theme   *xcursor.Theme
	cursors map[[2]int]x11.Cursor // by shape and size
	src     *x11Source            // the drag this program started
	dri3    *x11.DRI3
	pres    *x11.Present
	randr   *x11.RandR

	atoms map[string]x11.Atom
	wins  map[x11.Window]*x11Win
	order []*x11Win

	helper x11.Window // hidden window that owns selections and receives replies
	wake   chan struct{}

	keymap  keyboard
	keyst   keys.State
	compose composer
	lastKey x11.Timestamp
	lastBtn x11.Timestamp
	now     x11.Timestamp // latest server time seen, for selection ownership

	dpi, scale float32
	supported  map[x11.Atom]bool
	wmName     string
	clip       *x11Clip
	grab       *x11Win // window holding a popup grab
	lockWin    *x11Win // window with a locked pointer
	closed     bool
}

func newX11(cfg backend.Config) (backend.Backend, error) {
	display := cfg.DisplayName
	if display == "" {
		display = cfg.Getenv("DISPLAY")
	}
	if display == "" {
		return nil, fmt.Errorf("%w: DISPLAY is not set", backend.ErrNoDisplay)
	}
	var opts []x11.Option
	if f := cfg.Getenv("XAUTHORITY"); f != "" {
		opts = append(opts, x11.WithAuthorityFile(f))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := x11.Dial(ctx, display, opts...)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", backend.ErrNoDisplay, err)
	}
	b := &x11Backend{cfg: cfg, c: c, scr: c.Screen(0), atoms: map[string]x11.Atom{}, wins: map[x11.Window]*x11Win{},
		wake: make(chan struct{}, 1), scale: 1, dpi: 96}
	b.root = b.scr.Root
	if d, err := x11.ParseDisplay(display); err == nil {
		b.disp = d.Number
	}
	if err := b.init(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return b, nil
}

func (b *x11Backend) init(ctx context.Context) error {
	b.shm, _ = x11.InitSHM(ctx, b.c)
	b.xi, _ = x11.InitXInput2(ctx, b.c)
	b.xfixes, _ = x11.InitXFixes(ctx, b.c)
	b.render, _ = x11.InitRender(ctx, b.c)
	b.dri3, _ = x11.InitDRI3(ctx, b.c)
	b.pres, _ = x11.InitPresent(ctx, b.c)
	b.randr, _ = x11.InitRandR(ctx, b.c)
	if x, err := x11.InitXKB(ctx, b.c); err == nil {
		// Auto-repeat arrives as repeated presses without releases between.
		_, _ = x.PerClientFlags(ctx, x11.XKBUseCoreKbd, x11.XKBDetectableAutoRepeat, x11.XKBDetectableAutoRepeat)
	}
	id, err := b.c.NewWindowID()
	if err != nil {
		return err
	}
	if err := b.c.CreateWindow(id, x11.CreateWindowParams{Depth: 0, Parent: b.root, Width: 1, Height: 1, Class: x11.InputOnly,
		Visual: 0, Attrs: x11.WindowAttributes{Mask: x11.CWEventMask, EventMask: x11.MaskPropertyChange}}); err != nil {
		return err
	}
	b.helper = id
	b.loadKeyboard(ctx)
	b.loadWM(ctx)
	b.loadDPI(ctx)
	b.clip = newX11Clip(b)
	if b.randr != nil {
		_ = b.randr.SelectInput(b.root, 1) // screen change
	}
	b.c.ChangeWindowAttributes(b.root, x11.WindowAttributes{Mask: x11.CWEventMask, EventMask: x11.MaskPropertyChange | x11.MaskStructureNotify})
	return b.c.Sync(ctx)
}

// atom returns the named atom, interning it on first use; 0 on failure.
func (b *x11Backend) atom(name string) x11.Atom {
	if a, ok := b.atoms[name]; ok {
		return a
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := b.c.InternAtom(ctx, name, false)
	if err != nil {
		return 0
	}
	b.atoms[name] = a
	return a
}

func (b *x11Backend) Kind() backend.Kind { return backend.X11 }

func (b *x11Backend) Wake() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// Pump waits for X events and dispatches them.
func (b *x11Backend) Pump(ctx context.Context, timeout time.Duration) error {
	if b.closed {
		return backend.ErrClosed
	}
	if err := b.c.Err(); err != nil {
		return err
	}
	if b.drain() > 0 || timeout < 0 {
		return ctx.Err()
	}
	select {
	case <-b.wake:
		return nil
	default:
	}
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if timeout > 0 {
		var c2 context.CancelFunc
		wctx, c2 = context.WithTimeout(wctx, timeout)
		defer c2()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-b.wake:
			cancel()
		case <-wctx.Done():
		}
	}()
	ev, err := b.c.Next(wctx)
	cancel()
	<-done
	if err != nil {
		if wctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			if e := ctx.Err(); e != nil {
				return e
			}
			return nil
		}
		return err
	}
	b.handle(ev)
	b.drain()
	return nil
}

func (b *x11Backend) drain() int {
	n := 0
	for {
		ev, ok := b.c.Poll()
		if !ok {
			return n
		}
		n++
		b.handle(ev)
	}
}

// waitFor pumps events until done reports true or the deadline passes; it is
// how synchronous calls (reading a selection, a state change) wait on the server.
func (b *x11Backend) waitFor(d time.Duration, done func() bool) bool {
	deadline := time.Now().Add(d)
	for !done() {
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), left)
		ev, err := b.c.Next(ctx)
		cancel()
		if err != nil {
			return done()
		}
		b.handle(ev)
	}
	return true
}

func (b *x11Backend) sink(e event.Event) {
	if b.cfg.Sink != nil {
		b.cfg.Sink(e)
	}
}

func (b *x11Backend) WorkAreas() []placement.Rect {
	if r, ok := b.workArea(); ok {
		return []placement.Rect{r}
	}
	return []placement.Rect{{Width: int(b.scr.WidthPixels), Height: int(b.scr.HeightPixels)}}
}

func (b *x11Backend) Clipboard() backend.Clipboard { return b.clip }

func (b *x11Backend) Close() error {
	if b.closed {
		return nil
	}
	for _, w := range append([]*x11Win(nil), b.order...) {
		w.Close()
	}
	b.closed = true
	return b.c.Close()
}

// getProp reads a whole property of up to 1 MiB; ok is false when absent.
func (b *x11Backend) getProp(w x11.Window, prop, typ x11.Atom) (*x11.Property, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := b.c.GetProperty(ctx, w, prop, typ, 0, 1<<18, false)
	if err != nil || p == nil || p.Type == 0 {
		return nil, false
	}
	return p, true
}

func (b *x11Backend) u32s(p *x11.Property) []uint32 {
	if p == nil || p.Format != 32 {
		return nil
	}
	out := make([]uint32, 0, len(p.Value)/4)
	for i := 0; i+4 <= len(p.Value); i += 4 {
		out = append(out, b.u32(p.Value[i:]))
	}
	return out
}

func (b *x11Backend) u32(v []byte) uint32 {
	if b.c.Setup().ImageByteOrder == 1 { // the server's byte order is the connection's
		return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
	}
	return uint32(v[0]) | uint32(v[1])<<8 | uint32(v[2])<<16 | uint32(v[3])<<24
}

func (b *x11Backend) setCard32(w x11.Window, prop, typ x11.Atom, vals ...uint32) {
	buf := make([]byte, 0, len(vals)*4)
	for _, v := range vals {
		if b.c.Setup().ImageByteOrder == 1 {
			buf = append(buf, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
		} else {
			buf = append(buf, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		}
	}
	_ = b.c.ChangeProperty(x11.PropModeReplace, w, prop, typ, 32, buf)
}

// loadWM reads _NET_SUPPORTED and the window manager's name.
func (b *x11Backend) loadWM(ctx context.Context) {
	b.supported = map[x11.Atom]bool{}
	if p, ok := b.getProp(b.root, b.atom("_NET_SUPPORTED"), x11.AtomAtom); ok {
		for _, a := range b.u32s(p) {
			b.supported[x11.Atom(a)] = true
		}
	}
	b.wmName = ""
	if p, ok := b.getProp(b.root, b.atom("_NET_SUPPORTING_WM_CHECK"), x11.AtomWindow); ok {
		if v := b.u32s(p); len(v) > 0 {
			if n, ok := b.getProp(x11.Window(v[0]), b.atom("_NET_WM_NAME"), 0); ok {
				b.wmName = strings.ToLower(string(n.Value))
			}
		}
	}
}

// hasWM reports whether an EWMH window manager runs.
func (b *x11Backend) hasWM() bool { return len(b.supported) > 0 }

func (b *x11Backend) wmSupports(name string) bool { return b.supported[b.atom(name)] }

// loadDPI reads Xft.dpi from RESOURCE_MANAGER; the scale is dpi/96.
func (b *x11Backend) loadDPI(ctx context.Context) {
	b.dpi, b.scale = 96, 1
	p, ok := b.getProp(b.root, x11.AtomResourceManager, x11.AtomString)
	if !ok {
		return
	}
	if d, ok := parseXftDPI(string(p.Value)); ok {
		b.dpi, b.scale = d, d/96
	}
}

// parseXftDPI finds the Xft.dpi resource in RESOURCE_MANAGER text (one
// "name: value" per line); a value outside 48 to 1536 is ignored.
func parseXftDPI(text string) (float32, bool) {
	var dpi float32
	var found bool
	for _, line := range strings.Split(text, "\n") {
		v, ok := strings.CutPrefix(line, "Xft.dpi:")
		if !ok {
			continue
		}
		var d float64
		if _, err := fmt.Sscanf(strings.TrimSpace(v), "%g", &d); err == nil && d >= 48 && d <= 1536 {
			dpi, found = float32(d), true
		}
	}
	return dpi, found
}

// workArea returns _NET_WORKAREA's first entry.
func (b *x11Backend) workArea() (placement.Rect, bool) {
	if p, ok := b.getProp(b.root, b.atom("_NET_WORKAREA"), x11.AtomCardinal); ok {
		if v := b.u32s(p); len(v) >= 4 && v[2] > 0 && v[3] > 0 {
			return placement.Rect{X: int(int32(v[0])), Y: int(int32(v[1])), Width: int(v[2]), Height: int(v[3])}, true
		}
	}
	return placement.Rect{}, false
}

func (b *x11Backend) screenRect() placement.Rect {
	return placement.Rect{Width: int(b.scr.WidthPixels), Height: int(b.scr.HeightPixels)}
}

var _ = os.Getpid
