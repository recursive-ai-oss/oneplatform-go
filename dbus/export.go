package dbus

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"sort"
	"strings"
)

// Access is the access mode of a [Property].
type Access uint8

// Property access modes.
const (
	// AccessRead is read-only.
	AccessRead Access = iota
	// AccessReadWrite is readable and writable.
	AccessReadWrite
	// AccessWrite is write-only.
	AccessWrite
)

// String returns the access as introspection XML spells it.
func (a Access) String() string {
	switch a {
	case AccessReadWrite:
		return "readwrite"
	case AccessWrite:
		return "write"
	}
	return "read"
}

// Arg describes a method or signal argument for introspection and for
// checking and encoding.
type Arg struct {
	// Name is optional, shown in introspection data.
	Name string
	// Signature is one complete type.
	Signature Signature
}

// Method is an exported method.
type Method struct {
	// Name is the member name.
	Name string
	// In lists the arguments. When non-empty, a call whose body signature
	// differs is refused with InvalidArgs before Handler runs.
	In []Arg
	// Out lists the results. When non-empty its signatures are the reply's
	// signature, so Handler may return values that need one.
	Out []Arg
	// Handler runs when the method is called, on the connection's delivery
	// goroutine or through its dispatcher. It returns the reply body. An
	// *Error becomes an error reply with that name and text; any other error
	// becomes org.freedesktop.DBus.Error.Failed with the error's text.
	Handler func(call *Message) ([]any, error)
}

// Signal describes a signal the interface emits, for introspection.
type Signal struct {
	// Name is the member name.
	Name string
	// Args lists the arguments.
	Args []Arg
}

// Property is an exported property, served through
// org.freedesktop.DBus.Properties.
type Property struct {
	// Name is the property name.
	Name string
	// Signature is one complete type; values are sent as variants of it.
	Signature Signature
	// Access says what Get and Set may do.
	Access Access
	// Get returns the current value. A nil Get on a readable property makes
	// it read as an error.
	Get func() (any, error)
	// Set stores a new value of the declared signature.
	Set func(Variant) error
}

// Interface is an exported interface of an object.
type Interface struct {
	// Name is the interface name.
	Name string
	// Methods, Signals and Properties are what the interface offers.
	Methods    []Method
	Signals    []Signal
	Properties []Property
}

type object struct {
	ifaces map[string]*Interface
}

// Export serves the interfaces at path. The connection answers
// org.freedesktop.DBus.Introspectable, .Properties and .Peer for the object
// itself, and Introspect also lists exported child paths. It returns
// [ErrExists] when path is already exported and wraps [ErrInvalid] for invalid
// names.
func (c *Conn) Export(path ObjectPath, ifaces ...Interface) error {
	if !path.Valid() {
		return invalid("%q is not an object path", path)
	}
	o := &object{ifaces: map[string]*Interface{}}
	for i := range ifaces {
		in := ifaces[i]
		if !ValidInterfaceName(in.Name) {
			return invalid("%q is not an interface name", in.Name)
		}
		if o.ifaces[in.Name] != nil {
			return invalid("interface %q exported twice", in.Name)
		}
		for _, m := range in.Methods {
			if !ValidMemberName(m.Name) || m.Handler == nil {
				return invalid("method %q needs a valid name and a handler", m.Name)
			}
			for _, a := range append(append([]Arg{}, m.In...), m.Out...) {
				if !a.Signature.IsSingle() {
					return invalid("method %q argument signature %q is not one complete type", m.Name, a.Signature)
				}
			}
		}
		for _, p := range in.Properties {
			if !ValidMemberName(p.Name) || !p.Signature.IsSingle() {
				return invalid("property %q needs a valid name and one complete type", p.Name)
			}
		}
		o.ifaces[in.Name] = &in
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.objects[path] != nil {
		return fmt.Errorf("%w: %s", ErrExists, path)
	}
	c.objects[path] = o
	return nil
}

// Unexport stops serving path. Later calls get UnknownObject.
func (c *Conn) Unexport(path ObjectPath) {
	c.mu.Lock()
	delete(c.objects, path)
	c.mu.Unlock()
}

const (
	ifaceIntrospectable = "org.freedesktop.DBus.Introspectable"
	ifaceProperties     = "org.freedesktop.DBus.Properties"
	ifacePeer           = "org.freedesktop.DBus.Peer"
)

func concatSigs(args []Arg) Signature {
	var b strings.Builder
	for _, a := range args {
		b.WriteString(string(a.Signature))
	}
	return Signature(b.String())
}

// serve answers one incoming method call.
func (c *Conn) serve(call *Message) {
	body, sig, err := c.handle(call)
	if call.Flags&FlagNoReplyExpected != 0 {
		return
	}
	var reply *Message
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Name: ErrorNameFailed, Text: err.Error()}
		}
		reply = call.NewError(e.Name, e.Text)
	} else {
		reply = call.NewReply()
		// A file a handler returns travels beside the reply.
		for i, v := range body {
			if f, ok := v.(*os.File); ok {
				body[i] = reply.AddFile(f)
			}
		}
		reply.Body, reply.Signature = body, sig
	}
	if c.Send(context.Background(), reply) != nil {
		// The reply may fail to encode (a handler returned a value that does
		// not fit its signature); tell the caller rather than leave it hanging.
		if e := call.NewError(ErrorNameFailed, "the method's reply could not be encoded"); err == nil {
			_ = c.Send(context.Background(), e)
		}
	}
}

func rpcErr(name, format string, args ...any) error {
	return &Error{Name: name, Text: fmt.Sprintf(format, args...)}
}

func (c *Conn) handle(call *Message) ([]any, Signature, error) {
	c.mu.Lock()
	o := c.objects[call.Path]
	var kids []string
	if o == nil || call.Interface == ifaceIntrospectable {
		kids = c.childNames(call.Path)
	}
	c.mu.Unlock()
	switch call.Interface {
	case ifacePeer:
		return c.peer(call)
	case ifaceIntrospectable:
		if o == nil && len(kids) == 0 {
			return nil, "", rpcErr(ErrorNameUnknownObject, "no object at %s", call.Path)
		}
		if call.Member != "Introspect" {
			return nil, "", rpcErr(ErrorNameUnknownMethod, "no method %s on %s", call.Member, call.Interface)
		}
		return []any{introspectXML(o, kids)}, "s", nil
	}
	if o == nil {
		return nil, "", rpcErr(ErrorNameUnknownObject, "no object at %s", call.Path)
	}
	if call.Interface == ifaceProperties {
		return o.properties(call)
	}
	if call.Interface == "" {
		names := make([]string, 0, len(o.ifaces))
		for n := range o.ifaces {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if m := o.ifaces[n].method(call.Member); m != nil {
				return runMethod(m, call)
			}
		}
		return nil, "", rpcErr(ErrorNameUnknownMethod, "no method %s at %s", call.Member, call.Path)
	}
	in := o.ifaces[call.Interface]
	if in == nil {
		return nil, "", rpcErr(ErrorNameUnknownInterface, "no interface %s at %s", call.Interface, call.Path)
	}
	m := in.method(call.Member)
	if m == nil {
		return nil, "", rpcErr(ErrorNameUnknownMethod, "no method %s on %s", call.Member, call.Interface)
	}
	return runMethod(m, call)
}

func (in *Interface) method(name string) *Method {
	for i := range in.Methods {
		if in.Methods[i].Name == name {
			return &in.Methods[i]
		}
	}
	return nil
}

func runMethod(m *Method, call *Message) ([]any, Signature, error) {
	if len(m.In) > 0 && call.Signature != concatSigs(m.In) {
		return nil, "", rpcErr(ErrorNameInvalidArgs, "%s takes (%s), got (%s)", m.Name, concatSigs(m.In), call.Signature)
	}
	if len(m.In) == 0 && call.Signature != "" && len(m.Out) > 0 {
		return nil, "", rpcErr(ErrorNameInvalidArgs, "%s takes no arguments, got (%s)", m.Name, call.Signature)
	}
	body, err := m.Handler(call)
	if err != nil {
		return nil, "", err
	}
	return body, concatSigs(m.Out), nil
}

// childNames lists the immediate child path elements below p that lead to
// exported objects. Called with c.mu held.
func (c *Conn) childNames(p ObjectPath) []string {
	prefix := string(p)
	if prefix != "/" {
		prefix += "/"
	}
	seen := map[string]bool{}
	for q := range c.objects {
		s := string(q)
		if q == p || !strings.HasPrefix(s, prefix) {
			continue
		}
		rest := s[len(prefix):]
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[:i]
		}
		seen[rest] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *Conn) peer(call *Message) ([]any, Signature, error) {
	switch call.Member {
	case "Ping":
		return nil, "", nil
	case "GetMachineId":
		return []any{machineID()}, "s", nil
	}
	return nil, "", rpcErr(ErrorNameUnknownMethod, "no method %s on %s", call.Member, ifacePeer)
}

// machineID reads the D-Bus machine id; without one it returns the all-zero
// id, which no bus hands out.
func machineID() string {
	for _, p := range []string{"/var/lib/dbus/machine-id", "/etc/machine-id"} {
		if b, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(b)); len(s) == 32 {
				return s
			}
		}
	}
	return strings.Repeat("0", 32)
}

func (o *object) properties(call *Message) ([]any, Signature, error) {
	bad := func(want string) error {
		return rpcErr(ErrorNameInvalidArgs, "%s takes (%s), got (%s)", call.Member, want, call.Signature)
	}
	lookup := func(iface string) (*Interface, error) {
		in := o.ifaces[iface]
		if in == nil {
			return nil, rpcErr(ErrorNameUnknownInterface, "no interface %s", iface)
		}
		return in, nil
	}
	find := func(in *Interface, name string) (*Property, error) {
		for i := range in.Properties {
			if in.Properties[i].Name == name {
				return &in.Properties[i], nil
			}
		}
		return nil, rpcErr(ErrorNameUnknownProperty, "no property %s on %s", name, in.Name)
	}
	read := func(p *Property) (Variant, error) {
		if p.Access == AccessWrite || p.Get == nil {
			return Variant{}, rpcErr(ErrorNameFailed, "property %s cannot be read", p.Name)
		}
		v, err := p.Get()
		if err != nil {
			return Variant{}, err
		}
		return Variant{Sig: p.Signature, Value: v}, nil
	}
	switch call.Member {
	case "Get":
		var iface, name string
		if call.Signature != "ss" || call.Store(&iface, &name) != nil {
			return nil, "", bad("ss")
		}
		in, err := lookup(iface)
		if err != nil {
			return nil, "", err
		}
		p, err := find(in, name)
		if err != nil {
			return nil, "", err
		}
		v, err := read(p)
		return []any{v}, "v", err
	case "GetAll":
		var iface string
		if call.Signature != "s" || call.Store(&iface) != nil {
			return nil, "", bad("s")
		}
		in, err := lookup(iface)
		if err != nil {
			return nil, "", err
		}
		all := map[string]Variant{}
		for i := range in.Properties {
			p := &in.Properties[i]
			if p.Access == AccessWrite {
				continue
			}
			v, err := read(p)
			if err != nil {
				return nil, "", err
			}
			all[p.Name] = v
		}
		return []any{all}, "a{sv}", nil
	case "Set":
		var iface, name string
		var v Variant
		if call.Signature != "ssv" || call.Store(&iface, &name, &v) != nil {
			return nil, "", bad("ssv")
		}
		in, err := lookup(iface)
		if err != nil {
			return nil, "", err
		}
		p, err := find(in, name)
		if err != nil {
			return nil, "", err
		}
		if p.Access == AccessRead || p.Set == nil {
			return nil, "", rpcErr(ErrorNamePropertyReadOnly, "property %s is read-only", name)
		}
		if v.Sig != p.Signature {
			return nil, "", rpcErr(ErrorNameInvalidArgs, "property %s has type %s, got %s", name, p.Signature, v.Sig)
		}
		return nil, "", p.Set(v)
	}
	return nil, "", rpcErr(ErrorNameUnknownMethod, "no method %s on %s", call.Member, ifaceProperties)
}

const introspectHeader = `<!DOCTYPE node PUBLIC "-//freedesktop//DTD D-BUS Object Introspection 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/introspect.dtd">
`

func introspectXML(o *object, kids []string) string {
	var b strings.Builder
	b.WriteString(introspectHeader)
	b.WriteString("<node>\n")
	b.WriteString(` <interface name="org.freedesktop.DBus.Introspectable">
  <method name="Introspect"><arg name="xml_data" type="s" direction="out"/></method>
 </interface>
 <interface name="org.freedesktop.DBus.Peer">
  <method name="Ping"/>
  <method name="GetMachineId"><arg name="machine_uuid" type="s" direction="out"/></method>
 </interface>
`)
	if o != nil {
		b.WriteString(` <interface name="org.freedesktop.DBus.Properties">
  <method name="Get"><arg name="interface_name" type="s" direction="in"/><arg name="property_name" type="s" direction="in"/><arg name="value" type="v" direction="out"/></method>
  <method name="GetAll"><arg name="interface_name" type="s" direction="in"/><arg name="properties" type="a{sv}" direction="out"/></method>
  <method name="Set"><arg name="interface_name" type="s" direction="in"/><arg name="property_name" type="s" direction="in"/><arg name="value" type="v" direction="in"/></method>
  <signal name="PropertiesChanged"><arg name="interface_name" type="s"/><arg name="changed_properties" type="a{sv}"/><arg name="invalidated_properties" type="as"/></signal>
 </interface>
`)
		names := make([]string, 0, len(o.ifaces))
		for n := range o.ifaces {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			writeInterface(&b, o.ifaces[n])
		}
	}
	for _, k := range kids {
		fmt.Fprintf(&b, " <node name=\"%s\"/>\n", html.EscapeString(k))
	}
	b.WriteString("</node>\n")
	return b.String()
}

func writeInterface(b *strings.Builder, in *Interface) {
	fmt.Fprintf(b, " <interface name=\"%s\">\n", html.EscapeString(in.Name))
	args := func(as []Arg, dir string) {
		for _, a := range as {
			fmt.Fprintf(b, "<arg")
			if a.Name != "" {
				fmt.Fprintf(b, " name=\"%s\"", html.EscapeString(a.Name))
			}
			fmt.Fprintf(b, " type=\"%s\"", html.EscapeString(string(a.Signature)))
			if dir != "" {
				fmt.Fprintf(b, " direction=\"%s\"", dir)
			}
			b.WriteString("/>")
		}
	}
	for _, m := range in.Methods {
		fmt.Fprintf(b, "  <method name=\"%s\">", html.EscapeString(m.Name))
		args(m.In, "in")
		args(m.Out, "out")
		b.WriteString("</method>\n")
	}
	for _, s := range in.Signals {
		fmt.Fprintf(b, "  <signal name=\"%s\">", html.EscapeString(s.Name))
		args(s.Args, "")
		b.WriteString("</signal>\n")
	}
	for _, p := range in.Properties {
		fmt.Fprintf(b, "  <property name=\"%s\" type=\"%s\" access=\"%s\"/>\n", html.EscapeString(p.Name), html.EscapeString(string(p.Signature)), p.Access)
	}
	b.WriteString(" </interface>\n")
}
