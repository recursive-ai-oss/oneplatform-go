package shell

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	portalService = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	requestIface  = "org.freedesktop.portal.Request"
)

type config struct {
	address string
	conn    *dbus.Conn
	app     dbus.PortalApp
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

// Desktop is a connection to the session bus and the desktop services on it.
// It is safe for concurrent use.
type Desktop struct {
	conn    *dbus.Conn
	ownConn bool
	addr    string // the bus address dialled, empty over WithConn
	tokens  atomic.Uint64
	salt    string

	mu       sync.Mutex
	closers  []func()
	closed   bool
	notifier *notifier
	trays    int
}

// Open connects to the session bus (or the one [WithBusAddress] names) and
// returns a Desktop. It fails with the dial error when there is no bus.
func Open(ctx context.Context, opts ...Option) (*Desktop, error) {
	var cfg config
	for _, o := range opts {
		o(&cfg)
	}
	d := &Desktop{conn: cfg.conn}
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

// Conn returns the bus connection, for calls the services do not wrap.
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
func (d *Desktop) PortalRegistration() dbus.PortalRegistration { return d.conn.PortalRegistration() }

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
	body := append(append([]any{}, args...), opts)
	reply, err := d.conn.Call(ctx, dbus.NewMethodCall(portalService, portalPath, iface, method, body...))
	if err != nil {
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
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2e9)
			defer cancel()
			d.conn.Call(cctx, dbus.NewMethodCall(portalService, handle, requestIface, "Close"))
		}
		return nil, ctx.Err()
	case <-d.conn.Done():
		return nil, errors.Join(ErrClosed, d.conn.Err())
	}
}

// responseError turns a response code into the error a caller sees: nil for
// success, [ErrCancelled] for the user's refusal, a [*PortalError] otherwise.
func responseError(service string, code uint32) error {
	switch code {
	case 0:
		return nil
	case 1:
		return ErrCancelled
	}
	return &PortalError{Service: service, Response: code}
}

// strVariant and friends build option values.
func sv(s string) dbus.Variant { return dbus.Variant{Sig: "s", Value: s} }
func bv(b bool) dbus.Variant   { return dbus.Variant{Sig: "b", Value: b} }
