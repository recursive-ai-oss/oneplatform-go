package shell

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
)

const (
	portalService = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	requestIface  = "org.freedesktop.portal.Request"
)

type config struct {
	parent  Parent
	appName string
	address string
	conn    *dbus.Conn
	app     dbus.PortalApp
	standIn *StandIn
}

// Option configures [Open].
type Option func(*config)

// WithBusAddress connects to the bus at address (a D-Bus address string)
// instead of the session bus named by the environment.
func WithBusAddress(address string) Option { return func(c *config) { c.address = address } }

// WithConn serves the Desktop over an existing connection, which the Desktop
// does not close. The portal application id set on it applies.
func WithConn(conn *dbus.Conn) Option { return func(c *config) { c.conn = conn } }

// WithPortalApp declares the application id (and, with CreateDesktopEntry,
// writes the desktop entry the portal requires) before the first portal call.
// Programs started from a desktop entry or a systemd scope named after their
// id need no declaration.
func WithPortalApp(app dbus.PortalApp) Option { return func(c *config) { c.app = app } }

// WithParent sets the parent of the dialogs that name none. The default is no
// parent.
func WithParent(p Parent) Option { return func(c *config) { c.parent = p } }

// WithAppName names the application where a service shows a name of its own:
// the freedesktop notification server, beside each title. The default is none.
func WithAppName(name string) Option { return func(c *config) { c.appName = name } }

// Desktop is a connection to the session bus and the desktop services on it.
// It is safe for concurrent use.
type Desktop struct {
	parent  Parent
	appName string
	notes   *queue[NotificationEvent]
	conn    *dbus.Conn
	ownConn bool
	addr    string        // the bus address dialled, empty over WithConn
	native  nativeDesktop // set where the services are not on a bus
	tokens  atomic.Uint64
	salt    string

	mu       sync.Mutex
	closers  []func()
	closed   bool
	notifier *notifier
	trays    int
	shown    []*Tray // every icon made, for Trays
}

// Open returns the desktop's services. On Linux it connects to the session bus
// (or the one [WithBusAddress] names) and fails with the dial error when there
// is no bus. On Windows, unless a bus is named, the services are those of the
// Win32 shell; [Desktop.Conn] is then nil.
func Open(ctx context.Context, opts ...Option) (*Desktop, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.standIn != nil {
		return &Desktop{parent: cfg.parent, appName: cfg.appName, native: cfg.standIn.open()}, nil
	}
	d := &Desktop{conn: cfg.conn, parent: cfg.parent, appName: cfg.appName}
	if cfg.conn == nil && cfg.address == "" {
		n, err := openNative()
		if err != nil {
			return nil, err
		}
		if n != nil {
			d.native = n
			return d, nil
		}
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	d.salt = hex.EncodeToString(b[:])
	if d.conn == nil {
		addr := cfg.address
		if addr == "" {
			var err error
			if addr, err = dbus.SessionAddress(); err != nil {
				return nil, err
			}
		}
		c, err := dbus.Dial(ctx, addr)
		if err != nil {
			return nil, err
		}
		d.conn, d.ownConn, d.addr = c, true, addr
	}
	if cfg.app.ID != "" {
		d.conn.SetPortalApp(cfg.app)
	}
	return d, nil
}

// Conn returns the bus connection, for calls the services do not wrap, or nil
// where the services are not on a bus.
func (d *Desktop) Conn() *dbus.Conn { return d.conn }

// Close stops every service opened from d (tray icons, shortcut sessions,
// notification listeners) and, when d dialled the bus itself, closes the
// connection. It is safe to call more than once.
func (d *Desktop) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	cl := d.closers
	d.closers = nil
	d.mu.Unlock()
	for i := len(cl) - 1; i >= 0; i-- {
		cl[i]()
	}
	if d.native != nil {
		return d.native.Close()
	}
	if d.ownConn {
		return d.conn.Close()
	}
	return nil
}

// onClose registers f to run when d closes; it reports false if d is closed.
func (d *Desktop) onClose(f func()) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.closers = append(d.closers, f)
	return true
}

// PortalRegistration reports how declaring the application id to the portal
// went; it is the zero value until a portal call needed it.
func (d *Desktop) PortalRegistration() dbus.PortalRegistration {
	if d.conn == nil {
		return dbus.PortalRegistration{}
	}
	return d.conn.PortalRegistration()
}

func (d *Desktop) token() string {
	return "oneplatform_" + d.salt + "_" + hex.EncodeToString([]byte{byte(d.tokens.Add(1))})
}

// requestPath predicts the object a portal request answers on
// (Request interface, "Handles"): the sender's unique name with the colon
// dropped and dots turned into underscores, then the handle token.
func (d *Desktop) requestPath(token string) dbus.ObjectPath {
	s := strings.ReplaceAll(strings.TrimPrefix(d.conn.UniqueName(), ":"), ".", "_")
	return dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + s + "/" + token)
}

// portalResult is a Request.Response: the code and the results dictionary.
type portalResult struct {
	Code    uint32
	Results map[string]dbus.Variant
}

// portalRequest makes a call that answers through a Request object: it
// subscribes to the Response signal before sending, so a fast answer is not
// lost, adds handle_token to opts, and waits for the response or ctx. A
// cancelled ctx closes the request at the portal.
//
// args are the call's arguments before the options dictionary.
func (d *Desktop) portalRequest(ctx context.Context, iface, method string, opts map[string]dbus.Variant, args ...any) (*portalResult, error) {
	d.conn.RegisterPortalApp(ctx)
	token := d.token()
	if opts == nil {
		opts = map[string]dbus.Variant{}
	}
	opts["handle_token"] = dbus.Variant{Sig: "s", Value: token}
	path := d.requestPath(token)
	got := make(chan portalResult, 1)
	sub, err := d.conn.Subscribe(ctx, dbus.MatchRule{Path: path, Interface: requestIface, Member: "Response"}, func(m *dbus.Message) {
		var r portalResult
		if m.Store(&r.Code, &r.Results) == nil {
			select {
			case got <- r:
			default:
			}
		}
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2e9)
		defer cancel()
		sub.Close(cctx)
	}()
	// A file argument travels as a descriptor beside the message.
	call := dbus.NewMethodCall(portalService, portalPath, iface, method)
	for _, a := range args {
		if f, ok := a.(*os.File); ok {
			a = call.AddFile(f)
		}
		call.Body = append(call.Body, a)
	}
	call.Body = append(call.Body, opts)
	if portalreq.NoBackend(ctx, d.conn, iface) {
		return nil, &UnavailableError{Service: iface, Interface: iface, BusName: portalService, Requirement: portalreq.MissingBackend}
	}
	// The portal answers a request at once with its handle, however long the
	// user then takes; one that does not is not there.
	ack, cancel := context.WithTimeout(ctx, portalAckTimeout)
	defer cancel()
	// Closing a request dismisses its dialog. Sent behind the call on the same
	// connection, it finds the request also when the handle is not yet known.
	dismiss := func(handle dbus.ObjectPath) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2e9)
		defer cancel()
		d.conn.Call(cctx, dbus.NewMethodCall(portalService, handle, requestIface, "Close"))
	}
	reply, err := d.conn.Call(ack, call)
	if err != nil {
		if ack.Err() != nil {
			dismiss(path)
		}
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil, &UnavailableError{Service: iface, Interface: iface, BusName: portalService, Requirement: "an XDG desktop portal that answers", Err: err}
		}
		return nil, err
	}
	var handle dbus.ObjectPath
	if reply.Store(&handle) == nil && handle != path && handle != "" {
		// A portal that does not honour handle_token answers on its own path.
		if s2, err := d.conn.Subscribe(ctx, dbus.MatchRule{Path: handle, Interface: requestIface, Member: "Response"}, func(m *dbus.Message) {
			var r portalResult
			if m.Store(&r.Code, &r.Results) == nil {
				select {
				case got <- r:
				default:
				}
			}
		}); err == nil {
			defer func() {
				cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2e9)
				defer cancel()
				s2.Close(cctx)
			}()
		}
	}
	select {
	case r := <-got:
		return &r, nil
	case <-ctx.Done():
		if handle != "" {
			dismiss(handle)
		}
		return nil, ctx.Err()
	case <-d.conn.Done():
		return nil, errors.Join(ErrClosed, d.conn.Err())
	}
}

// responseError turns a response code into the error a caller sees: nil for
// success, [ErrCanceled] for the user's refusal, a [*PortalError] otherwise.
func responseError(service string, code uint32) error {
	switch code {
	case 0:
		return nil
	case 1:
		return ErrCanceled
	}
	return &PortalError{Service: service, Response: code}
}

// strVariant and friends build option values.
func sv(s string) dbus.Variant { return dbus.Variant{Sig: "s", Value: s} }
func bv(b bool) dbus.Variant   { return dbus.Variant{Sig: "b", Value: b} }

const portalAckTimeout = 10 * time.Second

// Portal names one of the desktop portal's services.
type Portal string

// The portals [Desktop.PortalAvailable] is usually asked about.
const (
	FileChooserPortal     Portal = "org.freedesktop.portal.FileChooser"
	ScreenshotPortal      Portal = "org.freedesktop.portal.Screenshot"
	GlobalShortcutsPortal Portal = "org.freedesktop.portal.GlobalShortcuts"
)

// PortalAvailable reports whether the desktop portal offers the service: its
// version property answers within five seconds.
func (d *Desktop) PortalAvailable(ctx context.Context, p Portal) bool {
	if d.native != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	reply, err := d.conn.Object(portalService, portalPath).Call(ctx, "org.freedesktop.DBus.Properties.Get", string(p), "version")
	var v dbus.Variant
	return err == nil && reply.Store(&v) == nil && !portalreq.NoBackend(ctx, d.conn, string(p))
}
