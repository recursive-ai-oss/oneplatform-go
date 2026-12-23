package shell

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const (
	appIface = "org.freedesktop.Application"
	// argsKey carries the second launch's command line in the platform data
	// of Activate and Open, beside the standard "activation-token".
	argsKey = "recursiveai.org/args"
)

// ActivationKind says how a later launch reached the running instance.
type ActivationKind uint8

// Activation kinds.
const (
	// ActivateRequest means the second launch carried no addresses: bring
	// the window forward.
	ActivateRequest ActivationKind = iota + 1
	// OpenRequest means the second launch carried addresses to open.
	OpenRequest
	// ActionRequest means a desktop action was invoked.
	ActionRequest
)

// Activation is a later launch of the program, handed to the instance that
// already runs.
type Activation struct {
	// Kind is [ActivateRequest] unless the arguments held URIs.
	Kind ActivationKind
	// Args is the later launch's command-line arguments, without the
	// program name.
	Args []string
	// URIs are the arguments that are URIs (scheme://...), for
	// [OpenRequest].
	URIs []string
	// Action is the action name of an [ActionRequest].
	Action string
	// ActivationToken is the focus-stealing token the later launch passed
	// (the xdg-activation token or startup id), empty if none; pass it to the
	// window's activation call.
	ActivationToken string
}

// InstanceOption configures [Acquire].
type InstanceOption func(*instanceConfig)

type instanceConfig struct {
	token string
	addr  string
}

// WithActivationToken sets the activation token a second launch forwards.
// The default is $XDG_ACTIVATION_TOKEN, then $DESKTOP_STARTUP_ID.
func WithActivationToken(token string) InstanceOption {
	return func(c *instanceConfig) { c.token = token }
}

// WithInstanceBusAddress uses the bus at address instead of the session bus.
func WithInstanceBusAddress(address string) InstanceOption {
	return func(c *instanceConfig) { c.addr = address }
}

// Instance is a program's claim to be the only running copy of itself.
type Instance struct {
	conn    *dbus.Conn
	id      string
	path    dbus.ObjectPath
	primary bool
	events  *queue[Activation]
	mu      sync.Mutex
	closed  bool
}

// instancePath returns the object path the application interface of id is
// exported on: the id with dots as slashes and dashes as underscores,
// "org.example.My-App" being "/org/example/My_App" (the Desktop Entry
// specification's D-Bus Activation).
func instancePath(id string) dbus.ObjectPath {
	return dbus.ObjectPath("/" + strings.NewReplacer(".", "/", "-", "_").Replace(id))
}

// Acquire claims the bus name id, which must be a valid well-known name (and,
// for activation by a desktop entry, the entry's name). The first caller is
// the primary instance and receives later launches on [Instance.Events]. A
// later caller is not primary: Acquire hands args to the primary through
// org.freedesktop.Application (Open when an argument is a URI, Activate
// otherwise) and returns an Instance with Primary false; its program should
// exit.
func Acquire(ctx context.Context, id string, args []string, opts ...InstanceOption) (*Instance, error) {
	if !dbus.ValidBusName(id) || strings.HasPrefix(id, ":") || !instancePath(id).Valid() {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	var cfg instanceConfig
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.token == "" {
		cfg.token = os.Getenv("XDG_ACTIVATION_TOKEN")
	}
	if cfg.token == "" {
		cfg.token = os.Getenv("DESKTOP_STARTUP_ID")
	}
	addr := cfg.addr
	if addr == "" {
		var err error
		if addr, err = dbus.SessionAddress(); err != nil {
			return nil, err
		}
	}
	conn, err := dbus.Dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	in := &Instance{conn: conn, id: id, path: instancePath(id), events: newQueue[Activation]()}
	// Export before claiming the name so that a call arriving the moment we
	// become owner finds the object.
	if err := conn.Export(in.path, in.iface()); err != nil {
		in.shutdown()
		return nil, err
	}
	r, err := conn.RequestName(ctx, id, dbus.NameDoNotQueue)
	if err != nil {
		in.shutdown()
		return nil, err
	}
	if r == dbus.NamePrimaryOwner || r == dbus.NameAlreadyOwner {
		in.primary = true
		return in, nil
	}
	conn.Unexport(in.path)
	err = in.forward(ctx, args, cfg.token)
	in.events.close()
	if err != nil {
		in.shutdown()
		return nil, err
	}
	return in, nil
}

// Primary reports whether this is the running instance.
func (in *Instance) Primary() bool { return in.primary }

// UniqueName returns the bus connection's unique name, the owner of the
// instance's well-known name when [Instance.Primary].
func (in *Instance) UniqueName() string { return in.conn.UniqueName() }

// Path returns the object path of the application interface.
func (in *Instance) Path() string { return string(in.path) }

// Events returns the channel of later launches; it is closed on Close and, for
// a non-primary instance, at once.
func (in *Instance) Events() <-chan Activation { return in.events.out }

// Close releases the name and the connection. A closed primary lets the next
// Acquire become primary. It is safe to call more than once.
func (in *Instance) Close() error {
	in.mu.Lock()
	if in.closed {
		in.mu.Unlock()
		return nil
	}
	in.closed = true
	in.mu.Unlock()
	in.shutdown()
	return nil
}

func (in *Instance) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if in.primary {
		in.conn.ReleaseName(ctx, in.id)
	}
	in.conn.Close()
	in.events.close()
}

// splitArgs separates the URI arguments (scheme "://" before any other
// character that cannot be in a scheme).
func splitArgs(args []string) (uris []string) {
	for _, a := range args {
		if isURI(a) {
			uris = append(uris, a)
		}
	}
	return uris
}

func isURI(s string) bool {
	i := strings.Index(s, "://")
	if i < 1 {
		return false
	}
	for j := 0; j < i; j++ {
		c := s[j]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if j == 0 && !letter || !letter && !(c >= '0' && c <= '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func (in *Instance) forward(ctx context.Context, args []string, token string) error {
	data := map[string]dbus.Variant{argsKey: {Sig: "as", Value: append([]string{}, args...)}}
	if token != "" {
		data["activation-token"] = sv(token)
		data["desktop-startup-id"] = sv(token)
	}
	var call *dbus.Message
	if uris := splitArgs(args); len(uris) > 0 {
		call = dbus.NewMethodCall(in.id, in.path, appIface, "Open", uris, data)
	} else {
		call = dbus.NewMethodCall(in.id, in.path, appIface, "Activate", data)
	}
	_, err := in.conn.Call(ctx, call)
	return err
}

// maxActivationArgs bounds what a peer can make the primary hold.
const maxActivationArgs = 4096

func (in *Instance) iface() dbus.Interface {
	read := func(data map[string]dbus.Variant) (args []string, token string) {
		if v, ok := data[argsKey]; ok {
			args = stringList(v)
			if len(args) > maxActivationArgs {
				args = args[:maxActivationArgs]
			}
		}
		if v, ok := data["activation-token"]; ok {
			token, _ = v.Value.(string)
		} else if v, ok := data["desktop-startup-id"]; ok {
			token, _ = v.Value.(string)
		}
		return
	}
	bad := &dbus.Error{Name: dbus.ErrorNameInvalidArgs, Text: "bad arguments"}
	return dbus.Interface{
		Name: appIface,
		Methods: []dbus.Method{
			{Name: "Activate", In: []dbus.Arg{{Name: "platform_data", Signature: "a{sv}"}}, Handler: func(c *dbus.Message) ([]any, error) {
				var data map[string]dbus.Variant
				if c.Store(&data) != nil {
					return nil, bad
				}
				args, tok := read(data)
				in.events.push(Activation{Kind: ActivateRequest, Args: args, ActivationToken: tok})
				return nil, nil
			}},
			{Name: "Open", In: []dbus.Arg{{Name: "uris", Signature: "as"}, {Name: "platform_data", Signature: "a{sv}"}}, Handler: func(c *dbus.Message) ([]any, error) {
				var uris []string
				var data map[string]dbus.Variant
				if c.Store(&uris, &data) != nil {
					return nil, bad
				}
				args, tok := read(data)
				if args == nil {
					args = uris
				}
				if len(uris) > maxActivationArgs {
					uris = uris[:maxActivationArgs]
				}
				in.events.push(Activation{Kind: OpenRequest, Args: args, URIs: uris, ActivationToken: tok})
				return nil, nil
			}},
			{Name: "ActivateAction", In: []dbus.Arg{{Name: "action_name", Signature: "s"}, {Name: "parameter", Signature: "av"}, {Name: "platform_data", Signature: "a{sv}"}}, Handler: func(c *dbus.Message) ([]any, error) {
				var name string
				var param []dbus.Variant
				var data map[string]dbus.Variant
				if c.Store(&name, &param, &data) != nil {
					return nil, bad
				}
				args, tok := read(data)
				in.events.push(Activation{Kind: ActionRequest, Action: name, Args: args, ActivationToken: tok})
				return nil, nil
			}},
		},
	}
}
