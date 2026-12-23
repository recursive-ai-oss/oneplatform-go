//go:build linux

// Package wl is the Wayland client side of oneplatform: it turns the
// protocol objects of package wayland into windows, popups, overlay surfaces,
// input events, a clipboard and shared-memory presentation.
//
// A Display owns one connection and one event loop. Everything on a Display,
// its windows and its seat belongs to the goroutine that calls Run (or Step);
// other goroutines reach it with Post. Handlers registered by the application
// run on that goroutine and may call any method.
package wl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// ErrMissingGlobal is wrapped by the error Open returns when the compositor
// lacks a global every client needs (wl_compositor, wl_shm, xdg_wm_base).
var ErrMissingGlobal = errors.New("wl: compositor lacks a required global")

// ErrUnsupported is wrapped by errors for features the compositor does not
// offer, for example layer surfaces on a compositor without wlr-layer-shell.
var ErrUnsupported = errors.New("wl: not supported by the compositor")

// Option configures Open.
type Option func(*openOptions)

type openOptions struct {
	wl []wayland.Option
}

// WithConnectOptions passes options (socket, runtime directory, tracing) to
// wayland.Connect.
func WithConnectOptions(o ...wayland.Option) Option {
	return func(c *openOptions) { c.wl = append(c.wl, o...) }
}

// Display is a connection to a compositor with its bound globals.
type Display struct {
	conn    *wayland.Conn
	reg     *wayland.Registry
	globals []wayland.Global

	comp     *wayland.Compositor
	shm      *wayland.Shm
	wm       *wayland.XdgWmBase
	deco     *wayland.ZxdgDecorationManagerV1
	fscale   *wayland.WpFractionalScaleManagerV1
	viewport *wayland.WpViewporter
	cursor   *wayland.WpCursorShapeManagerV1
	activ    *wayland.XdgActivationV1
	icons    *wayland.XdgToplevelIconManagerV1
	layer    *wayland.ZwlrLayerShellV1
	dmabuf   *wayland.ZwpLinuxDmabufV1
	exporter *wayland.ZxdgExporterV2

	dmabufInfo dmabufState

	argb bool // wl_shm announced ARGB8888 (always, by the protocol, but checked)

	outputs   []*Output
	onOutputs func()

	appmenu        *wayland.OrgKdeKwinAppmenuManager
	gestures       *wayland.ZwpPointerGesturesV1
	gestureVersion uint32
	exporterV1     *wayland.ZxdgExporterV1
	// ForeignV1 exports windows through xdg-foreign version 1 where the
	// compositor offers both, for a portal backend that imports only that.
	ForeignV1 bool
	seat      *Seat
	windows   map[*wayland.Surface]*Window

	mu     sync.Mutex
	posted []func()
	wake   context.CancelFunc
	woken  bool // a Wake or Post arrived while no Step was waiting
	closed bool
}

// Open connects to the compositor, binds the globals it offers and returns
// once the first round trip (outputs, seat capabilities) has completed.
func Open(ctx context.Context, opts ...Option) (*Display, error) {
	var o openOptions
	for _, f := range opts {
		f(&o)
	}
	if os.Getenv("WAYLAND_DEBUG") != "" {
		// As libwayland does: print the protocol messages.
		o.wl = append(o.wl, wayland.WithTrace(os.Stderr))
	}
	c, err := wayland.Connect(ctx, o.wl...)
	if err != nil {
		return nil, err
	}
	d := &Display{conn: c, windows: map[*wayland.Surface]*Window{}}
	if err := d.setup(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return d, nil
}

func (d *Display) setup(ctx context.Context) error {
	reg, globals, err := d.conn.Registry(ctx)
	if err != nil {
		return err
	}
	d.reg, d.globals = reg, globals
	need := func(iface string) (wayland.Global, error) {
		g, ok := wayland.Find(globals, iface)
		if !ok {
			return g, fmt.Errorf("%w: %s", ErrMissingGlobal, iface)
		}
		return g, nil
	}
	g, err := need("wl_compositor")
	if err != nil {
		return err
	}
	if d.comp, err = wayland.Bind[wayland.Compositor](reg, g, 6); err != nil {
		return err
	}
	if g, err = need("wl_shm"); err != nil {
		return err
	}
	if d.shm, err = wayland.Bind[wayland.Shm](reg, g, 1); err != nil {
		return err
	}
	d.shm.OnFormat(func(f wayland.ShmFormat) { d.argb = d.argb || f == wayland.ShmFormatArgb8888 })
	if g, err = need("xdg_wm_base"); err != nil {
		return err
	}
	if d.wm, err = wayland.Bind[wayland.XdgWmBase](reg, g, 6); err != nil {
		return err
	}
	d.wm.OnPing(d.wm.Pong)

	// Optional globals: a failed bind leaves the field nil, which every
	// user checks.
	opt := func(iface string, bind func(wayland.Global) error) {
		if g, ok := wayland.Find(globals, iface); ok {
			_ = bind(g)
		}
	}
	opt("zxdg_decoration_manager_v1", func(g wayland.Global) (err error) {
		d.deco, err = wayland.Bind[wayland.ZxdgDecorationManagerV1](reg, g, 1)
		return
	})
	opt("wp_fractional_scale_manager_v1", func(g wayland.Global) (err error) {
		d.fscale, err = wayland.Bind[wayland.WpFractionalScaleManagerV1](reg, g, 1)
		return
	})
	opt("wp_viewporter", func(g wayland.Global) (err error) {
		d.viewport, err = wayland.Bind[wayland.WpViewporter](reg, g, 1)
		return
	})
	opt("wp_cursor_shape_manager_v1", func(g wayland.Global) (err error) {
		d.cursor, err = wayland.Bind[wayland.WpCursorShapeManagerV1](reg, g, 1)
		return
	})
	opt("zxdg_exporter_v2", func(g wayland.Global) (err error) {
		d.exporter, err = wayland.Bind[wayland.ZxdgExporterV2](reg, g, 1)
		return
	})
	opt("zxdg_exporter_v1", func(g wayland.Global) (err error) {
		d.exporterV1, err = wayland.Bind[wayland.ZxdgExporterV1](reg, g, 1)
		return
	})
	opt("org_kde_kwin_appmenu_manager", func(g wayland.Global) (err error) {
		d.appmenu, err = wayland.Bind[wayland.OrgKdeKwinAppmenuManager](reg, g, min(g.Version, 2))
		return
	})
	opt("zwp_pointer_gestures_v1", func(g wayland.Global) (err error) {
		d.gestureVersion = min(g.Version, 3)
		d.gestures, err = wayland.Bind[wayland.ZwpPointerGesturesV1](reg, g, d.gestureVersion)
		return
	})
	opt("xdg_activation_v1", func(g wayland.Global) (err error) {
		d.activ, err = wayland.Bind[wayland.XdgActivationV1](reg, g, 1)
		return
	})
	opt("xdg_toplevel_icon_manager_v1", func(g wayland.Global) (err error) {
		d.icons, err = wayland.Bind[wayland.XdgToplevelIconManagerV1](reg, g, 1)
		return
	})
	opt("zwlr_layer_shell_v1", func(g wayland.Global) (err error) {
		d.layer, err = wayland.Bind[wayland.ZwlrLayerShellV1](reg, g, 4)
		return
	})
	opt("zwp_linux_dmabuf_v1", func(g wayland.Global) (err error) {
		d.dmabuf, err = wayland.Bind[wayland.ZwpLinuxDmabufV1](reg, g, 4)
		return
	})
	d.initDmabuf()
	for _, g := range globals {
		if g.Interface == "wl_output" {
			if err := d.addOutput(g); err != nil {
				return err
			}
		}
	}
	if g, ok := wayland.Find(globals, "wl_seat"); ok {
		if err := d.bindSeat(g); err != nil {
			return err
		}
	}
	reg.OnGlobal(func(name uint32, iface string, version uint32) {
		g := wayland.Global{Name: name, Interface: iface, Version: version}
		switch iface {
		case "wl_output":
			_ = d.addOutput(g)
		case "wl_seat":
			if d.seat == nil {
				_ = d.bindSeat(g)
			}
		}
	})
	reg.OnGlobalRemove(d.removeGlobal)
	if err := d.conn.Roundtrip(ctx); err != nil {
		return err
	}
	// Second round trip: seat capabilities and output modes arrive after the
	// binds the first one made.
	if err := d.conn.Roundtrip(ctx); err != nil {
		return err
	}
	if !d.argb {
		return errors.New("wl: wl_shm does not offer ARGB8888")
	}
	return nil
}

// Conn returns the underlying protocol connection, for tracing and for the
// platform seams that need its raw handle.
func (d *Display) Conn() *wayland.Conn { return d.conn }

// Has reports whether the compositor offers the named global interface.
func (d *Display) Has(iface string) bool {
	_, ok := wayland.Find(d.globals, iface)
	return ok
}

// Globals lists the interfaces the compositor advertised at connection time.
func (d *Display) Globals() []wayland.Global { return append([]wayland.Global(nil), d.globals...) }

// Seat returns the display's seat, or nil when the compositor has none
// (a headless compositor with no input devices).
func (d *Display) Seat() *Seat { return d.seat }

// Outputs returns the known outputs in the order they appeared.
func (d *Display) Outputs() []*Output { return append([]*Output(nil), d.outputs...) }

// Err reports why the connection ended, or nil while it is usable.
func (d *Display) Err() error { return d.conn.Err() }

// Post queues fn to run on the loop goroutine and wakes the loop. It is the
// only way, with Close, to reach a Display from another goroutine. fn is
// dropped if the Display has closed.
func (d *Display) Post(fn func()) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.posted = append(d.posted, fn)
	d.mu.Unlock()
	d.Wake()
}

// Wake makes a Step in progress return, or the next Step return at once. It
// is safe from any goroutine.
func (d *Display) Wake() {
	d.mu.Lock()
	d.woken = true
	wake := d.wake
	d.mu.Unlock()
	if wake != nil {
		wake()
	}
}

// Close ends the connection; a blocked Run or Step returns.
func (d *Display) Close() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.Wake()
	return d.conn.Close()
}

func (d *Display) runPosted() {
	d.mu.Lock()
	q := d.posted
	d.posted = nil
	d.mu.Unlock()
	for _, fn := range q {
		fn()
	}
}

// Poll dispatches the events the compositor has already sent and runs what is
// due, without waiting. It leaves a Wake for the next Step.
func (d *Display) Poll(ctx context.Context) error {
	// Long enough to read what is on the socket.
	sctx, cancel := context.WithTimeout(ctx, time.Millisecond)
	defer cancel()
	err := d.conn.Dispatch(sctx)
	d.runPosted()
	d.fireRepeats(time.Now())
	if err != nil && d.conn.Err() == nil && ctx.Err() == nil {
		return nil // nothing more to read
	}
	return err
}

// Step waits for compositor events, posted functions or the next key repeat,
// whichever comes first, runs what is due and returns. It returns ctx.Err()
// when ctx ends and the connection error if the compositor went away.
func (d *Display) Step(ctx context.Context) error {
	sctx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	// cancel is what Wake calls; it records that the cancellation is ours, so
	// it can be told apart from the caller cancelling ctx.
	var wokeUp atomic.Bool
	cancel := func() {
		wokeUp.Store(true)
		cancelWait()
	}
	d.mu.Lock()
	if d.woken {
		d.woken = false
		d.mu.Unlock()
		return d.Poll(ctx)
	}
	d.wake = cancel
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.wake = nil
		d.mu.Unlock()
	}()
	var stop context.CancelFunc = func() {}
	if at, ok := d.nextRepeat(); ok {
		sctx, stop = context.WithDeadline(sctx, at)
	}
	err := d.conn.Dispatch(sctx)
	stop()
	d.mu.Lock()
	d.woken = false
	d.mu.Unlock()
	d.runPosted()
	d.fireRepeats(time.Now())
	if err != nil && d.conn.Err() == nil {
		if ctx.Err() == nil {
			return nil // woken by Wake, Post or a repeat deadline
		}
		// The caller's timeout may have run out while the posted functions
		// ran; a wake that coincides with it is still not an error. Only a
		// cancellation by the caller is reported as one.
		if wokeUp.Load() && errors.Is(err, context.Canceled) && !errors.Is(ctx.Err(), context.Canceled) {
			return nil
		}
	}
	return err
}

// Run steps until ctx ends or the connection fails, and returns that error.
func (d *Display) Run(ctx context.Context) error {
	for {
		if err := d.Step(ctx); err != nil {
			return err
		}
	}
}

// Roundtrip waits until the compositor has processed every request made so
// far. Call it on the loop goroutine only.
func (d *Display) Roundtrip(ctx context.Context) error { return d.conn.Roundtrip(ctx) }

func (d *Display) removeGlobal(name uint32) {
	for i, o := range d.outputs {
		if o.global == name {
			d.outputs = append(d.outputs[:i], d.outputs[i+1:]...)
			d.notifyOutputs()
			return
		}
	}
}

// OnOutputs sets a function called when an output is added, removed or
// changed.
func (d *Display) OnOutputs(fn func()) { d.onOutputs = fn }

func (d *Display) notifyOutputs() {
	if d.onOutputs != nil {
		d.onOutputs()
	}
}
