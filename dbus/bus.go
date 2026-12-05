package dbus

import (
	"context"
)

// RequestNameFlags are the flags of [Conn.RequestName].
type RequestNameFlags uint32

// Flags of RequestName (specification, Message Bus Messages).
const (
	// NameAllowReplacement lets another connection that asks with
	// NameReplaceExisting take the name from this one.
	NameAllowReplacement RequestNameFlags = 1
	// NameReplaceExisting takes the name from its owner if that owner allows
	// replacement.
	NameReplaceExisting RequestNameFlags = 2
	// NameDoNotQueue fails instead of queueing when the name is taken.
	NameDoNotQueue RequestNameFlags = 4
)

// RequestNameReply is the outcome of [Conn.RequestName].
type RequestNameReply uint32

// Outcomes of RequestName.
const (
	// NamePrimaryOwner means the connection now owns the name.
	NamePrimaryOwner RequestNameReply = 1
	// NameInQueue means the connection waits behind the current owner.
	NameInQueue RequestNameReply = 2
	// NameExists means another connection owns it and the request did not queue.
	NameExists RequestNameReply = 3
	// NameAlreadyOwner means the connection owned the name already.
	NameAlreadyOwner RequestNameReply = 4
)

// ReleaseNameReply is the outcome of [Conn.ReleaseName].
type ReleaseNameReply uint32

// Outcomes of ReleaseName.
const (
	// NameReleased means the connection gave the name up.
	NameReleased ReleaseNameReply = 1
	// NameNonExistent means nobody owns the name.
	NameNonExistent ReleaseNameReply = 2
	// NameNotOwner means another connection owns the name.
	NameNotOwner ReleaseNameReply = 3
)

func (c *Conn) busCall(ctx context.Context, member string, out any, args ...any) error {
	r, err := c.Call(ctx, NewMethodCall(busName, busPath, busName, member, args...))
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return r.Store(out)
}

// RequestName asks the bus for the well-known name.
func (c *Conn) RequestName(ctx context.Context, name string, flags RequestNameFlags) (RequestNameReply, error) {
	var r uint32
	if err := c.busCall(ctx, "RequestName", &r, name, uint32(flags)); err != nil {
		return 0, err
	}
	return RequestNameReply(r), nil
}

// ReleaseName gives up the well-known name.
func (c *Conn) ReleaseName(ctx context.Context, name string) (ReleaseNameReply, error) {
	var r uint32
	if err := c.busCall(ctx, "ReleaseName", &r, name); err != nil {
		return 0, err
	}
	return ReleaseNameReply(r), nil
}

// NameHasOwner reports whether anyone owns name.
func (c *Conn) NameHasOwner(ctx context.Context, name string) (bool, error) {
	var r bool
	err := c.busCall(ctx, "NameHasOwner", &r, name)
	return r, err
}

// GetNameOwner returns the unique name that owns name; an unowned name is an
// [*Error] named org.freedesktop.DBus.Error.NameHasNoOwner.
func (c *Conn) GetNameOwner(ctx context.Context, name string) (string, error) {
	var r string
	err := c.busCall(ctx, "GetNameOwner", &r, name)
	return r, err
}

// EmitSignal broadcasts a signal from path. The signal carries no
// NoReplyExpected flag; the bus adds none.
func (c *Conn) EmitSignal(ctx context.Context, path ObjectPath, iface, member string, body ...any) error {
	return c.Send(ctx, NewSignal(path, iface, member, body...))
}

// EmitPropertiesChanged broadcasts org.freedesktop.DBus.Properties.PropertiesChanged
// for iface at path with the new values and the names whose values are only
// invalidated.
func (c *Conn) EmitPropertiesChanged(ctx context.Context, path ObjectPath, iface string, changed map[string]Variant, invalidated []string) error {
	m := NewSignal(path, "org.freedesktop.DBus.Properties", "PropertiesChanged", iface, changed, invalidated)
	m.Signature = "sa{sv}as"
	return c.Send(ctx, m)
}
