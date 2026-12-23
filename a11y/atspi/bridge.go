package atspi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// Object paths and interface names of AT-SPI2.
const (
	pathRoot     dbus.ObjectPath = "/org/a11y/atspi/accessible/root"
	pathFrame    dbus.ObjectPath = "/org/a11y/atspi/accessible/frame"
	pathNull     dbus.ObjectPath = "/org/a11y/atspi/null"
	nodePathBase                 = "/org/a11y/atspi/accessible/n"

	registryName = "org.a11y.atspi.Registry"

	ifAccessible = "org.a11y.atspi.Accessible"
	ifComponent  = "org.a11y.atspi.Component"
	ifAction     = "org.a11y.atspi.Action"
	ifValue      = "org.a11y.atspi.Value"
	ifText       = "org.a11y.atspi.Text"
	ifEditable   = "org.a11y.atspi.EditableText"
	ifApplicaton = "org.a11y.atspi.Application"
	ifSocket     = "org.a11y.atspi.Socket"
	ifEventObj   = "org.a11y.atspi.Event.Object"
	ifEventFocus = "org.a11y.atspi.Event.Focus"
	ifEventWin   = "org.a11y.atspi.Event.Window"
)

// ref is an AT-SPI2 object reference: the bus name and path, wire type (so).
type ref struct {
	name string
	path dbus.ObjectPath
}

func (r ref) wire() dbus.Struct { return dbus.Struct{r.name, r.path} }

// Option configures [Attach].
type Option func(*options)

type options struct {
	appName    string
	title      string
	origin     func() (x, y float64)
	size       func() (w, h float64)
	onActivate func(active bool)
	busAddress string // the accessibility bus; empty asks the session bus
	sessionBus string // the session bus; empty uses the environment
	always     bool   // register without waiting for org.a11y.Status
	version    string
}

// With takes the options every platform's bridge reads, such as
// [a11y.WithTitle].
func With(opts ...a11y.Option) Option {
	return func(o *options) {
		set := a11y.Apply(opts...)
		if set.AppName != "" {
			o.appName = set.AppName
		}
		if set.Title != "" {
			o.title = set.Title
		}
		if set.OnActivation != nil {
			o.onActivate = set.OnActivation
		}
		o.always = o.always || set.AlwaysRegister
	}
}

// WithWindowGeometry tells the bridge where the window is, for screen
// coordinates: origin is the content area's top-left on the screen, size its
// extent. Both are read on demand. Without it the window is at 0,0 and the
// size is that of the root node's bounds.
func WithWindowGeometry(origin func() (x, y float64), size func() (w, h float64)) Option {
	return func(o *options) { o.origin, o.size = origin, size }
}

// WithBusAddress connects to the accessibility bus at address instead of asking
// the session bus for it. WithSessionBusAddress does the same for the session
// bus; both exist for tests and sandboxes.
func WithBusAddress(address string) Option { return func(o *options) { o.busAddress = address } }

// WithSessionBusAddress sets the session bus address used to find the
// accessibility bus and the enabled flag; the default is the environment's.
func WithSessionBusAddress(address string) Option { return func(o *options) { o.sessionBus = address } }

// Bridge is an application's connection to AT-SPI2. All methods are safe for
// concurrent use.
type Bridge struct {
	prov a11y.Provider
	o    options
	conn *dbus.Conn // the accessibility bus
	sess *dbus.Conn // the session bus
	subs []*dbus.Subscription

	mu       sync.Mutex
	exported map[a11y.NodeID]struct{}
	states   map[a11y.NodeID]uint64
	kids     map[a11y.NodeID][]a11y.NodeID
	// What was worked out from the whole tree, dropped with each change the
	// application reports; gen counts the drops.
	layouts  map[a11y.NodeID]*a11ytree.Layout
	from     map[a11y.NodeID][]a11ytree.Source
	gen      uint64
	inactive atomic.Bool // the window is not the active one
	clip     windowClipboard
	parent   ref // the registry's reference to the application, once embedded
	embedded bool
	lastErr  error
	closed   bool

	geom        atomic.Pointer[[4]float64] // x, y, width, height set by SetGeometry
	active      atomic.Bool
	activations atomic.Int32
}

// Attach connects the provider to AT-SPI2. It returns an error wrapping
// [a11y.ErrUnavailable] when the session has no accessibility bus, and does
// not block on the registry: registration happens when the desktop wants
// assistive technology. The returned bridge keeps running until Close.
func Attach(ctx context.Context, p a11y.Provider, opts ...Option) (*Bridge, error) {
	o := options{appName: filepath.Base(os.Args[0]), version: "1"}
	for _, f := range opts {
		f(&o)
	}
	if o.title == "" {
		o.title = o.appName
	}
	b := &Bridge{prov: p, o: o, exported: map[a11y.NodeID]struct{}{}, states: map[a11y.NodeID]uint64{},
		kids: map[a11y.NodeID][]a11y.NodeID{}}
	var err error
	if o.busAddress == "" || o.sessionBus != "" {
		if o.sessionBus == "" {
			b.sess, err = dbus.DialSession(ctx)
		} else {
			b.sess, err = dbus.Dial(ctx, o.sessionBus)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: session bus: %v", a11y.ErrUnavailable, err)
		}
		if o.busAddress == "" {
			var addr string
			m, err := b.sess.Object("org.a11y.Bus", "/org/a11y/bus").Call(ctx, "org.a11y.Bus.GetAddress")
			if err == nil {
				err = m.Store(&addr)
			}
			if err != nil || addr == "" {
				b.sess.Close()
				return nil, fmt.Errorf("%w: org.a11y.Bus.GetAddress: %v", a11y.ErrUnavailable, err)
			}
			o.busAddress = addr
		}
	}
	b.conn, err = dbus.Dial(ctx, o.busAddress)
	if err != nil {
		if b.sess != nil {
			b.sess.Close()
		}
		return nil, fmt.Errorf("%w: accessibility bus: %v", a11y.ErrUnavailable, err)
	}
	b.o = o
	if err := b.exportFixed(); err != nil {
		b.Close()
		return nil, err
	}
	b.clip, _ = p.(windowClipboard)
	if w, ok := p.(windowActivity); ok {
		w.WatchWindowActive(b.setWindowActive)
	}
	if o.always || b.sess == nil {
		b.setActive(ctx, true)
		return b, nil
	}
	if err := b.watchStatus(ctx); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

// statusWanted reads org.a11y.Status: assistive technology is wanted when the
// desktop's accessibility switch or its screen-reader switch is on.
func (b *Bridge) statusWanted(ctx context.Context) bool {
	obj := b.sess.Object("org.a11y.Bus", "/org/a11y/bus")
	for _, prop := range []string{"IsEnabled", "ScreenReaderEnabled"} {
		m, err := obj.Call(ctx, "org.freedesktop.DBus.Properties.Get", "org.a11y.Status", prop)
		if err != nil {
			continue
		}
		var v dbus.Variant
		if m.Store(&v) == nil {
			if on, ok := v.Value.(bool); ok && on {
				return true
			}
		}
	}
	return false
}

func (b *Bridge) watchStatus(ctx context.Context) error {
	sub, err := b.sess.Subscribe(ctx, dbus.MatchRule{
		Interface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged",
		Path: "/org/a11y/bus",
	}, func(*dbus.Message) {
		// Calls must not run on the connection's delivery goroutine.
		go func() {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			b.setActive(c, b.statusWanted(c))
		}()
	})
	if err != nil {
		return fmt.Errorf("%w: watching org.a11y.Status: %v", a11y.ErrUnavailable, err)
	}
	b.subs = append(b.subs, sub)
	b.setActive(ctx, b.statusWanted(ctx))
	return nil
}

// setActive moves the bridge between wanted and unwanted, registering with the
// registry on the way up.
func (b *Bridge) setActive(ctx context.Context, on bool) {
	b.mu.Lock()
	if b.closed || b.active.Load() == on {
		b.mu.Unlock()
		return
	}
	b.active.Store(on)
	b.mu.Unlock()
	if on {
		b.activations.Add(1)
		if err := b.embed(ctx); err != nil {
			b.mu.Lock()
			b.lastErr = err
			b.mu.Unlock()
			b.active.Store(false)
			b.activations.Add(-1)
			return
		}
	}
	if f := b.o.onActivate; f != nil {
		f(on)
	}
}

// embed registers the application's root with the AT-SPI registry
// (org.a11y.atspi.Socket.Embed): the registry answers with its own reference,
// which becomes the application's parent, and lists the application.
func (b *Bridge) embed(ctx context.Context) error {
	call := dbus.NewMethodCall(registryName, pathRoot, ifSocket, "Embed", ref{b.conn.UniqueName(), pathRoot}.wire())
	call.Signature = "(so)"
	m, err := b.conn.Call(ctx, call)
	if err != nil {
		return fmt.Errorf("%w: Socket.Embed: %v", a11y.ErrUnavailable, err)
	}
	var r struct {
		Name string
		Path dbus.ObjectPath
	}
	if err := m.Store(&r); err != nil {
		return fmt.Errorf("%w: Socket.Embed reply: %v", a11y.ErrUnavailable, err)
	}
	name, path := r.Name, r.Path
	b.mu.Lock()
	b.parent, b.embedded = ref{name, path}, true
	b.mu.Unlock()
	b.emit(pathFrame, ifEventWin, "Activate", "", 0, 0, dbus.Variant{Sig: "i", Value: int32(0)})
	return nil
}

// SetGeometry tells the bridge where the window's content area is on the
// screen and how big it is, in logical pixels, so screen readers get screen
// coordinates. Call it when the window moves or resizes; it may be called from
// any goroutine. [WithWindowGeometry] replaces it with callbacks.
func (b *Bridge) SetGeometry(x, y, width, height float64) {
	b.geom.Store(&[4]float64{x, y, width, height})
}

// Active reports whether assistive technology is attached: the desktop wants it
// and the application is registered.
func (b *Bridge) Active() bool { return b.active.Load() }

// Err returns why the last attempt to register with the registry failed, or nil.
func (b *Bridge) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastErr
}

// Activations counts how many times the bridge became active.
func (b *Bridge) Activations() int { return int(b.activations.Load()) }

// Close removes the application from the accessibility bus. It is safe to
// call twice.
func (b *Bridge) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	b.mu.Unlock()
	b.active.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, s := range b.subs {
		s.Close(ctx)
	}
	var err error
	if b.conn != nil {
		err = errors.Join(err, b.conn.Close())
	}
	if b.sess != nil {
		err = errors.Join(err, b.sess.Close())
	}
	return err
}

// nodePath returns the object path of a node, which must be positive.
func nodePath(id a11y.NodeID) dbus.ObjectPath {
	return dbus.ObjectPath(nodePathBase + strconv.FormatInt(int64(id), 10))
}

// refOf returns the reference to a node and makes sure it is exported.
func (b *Bridge) refOf(id a11y.NodeID) ref {
	if id <= 0 {
		return ref{"", pathNull}
	}
	b.export(id)
	return ref{b.conn.UniqueName(), nodePath(id)}
}

func (b *Bridge) emit(path dbus.ObjectPath, iface, member, detail string, d1, d2 int32, data dbus.Variant) {
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed || !b.active.Load() {
		return
	}
	m := dbus.NewSignal(path, iface, member, detail, d1, d2, data, map[string]dbus.Variant{})
	m.Signature = "siiva{sv}"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = b.conn.Send(ctx, m)
}
