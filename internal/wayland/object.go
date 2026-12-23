//go:build linux

package wayland

import "sync/atomic"

// Proxy is the client-side handle of a protocol object. Every generated
// interface type implements it; it cannot be implemented elsewhere.
type Proxy interface {
	// ID is the object id on the wire; 0 for an object whose creation
	// failed.
	ID() uint32
	// Interface is the protocol interface name, for example "wl_surface".
	Interface() string
	// Version is the version this object was created or bound at.
	Version() uint32
	// MaxVersion is the newest version this library knows for the interface.
	MaxVersion() uint32
	// Conn is the connection the object belongs to.
	Conn() *Conn

	proxy() *object
	opName(event bool, op uint16) string
	dispatch(op uint16, d *decoder) error
}

// object is the state shared by every generated interface type.
type object struct {
	conn    *Conn
	id      uint32
	version uint32
	dead    atomic.Bool
}

func (o *object) proxy() *object { return o }

// ID implements Proxy.
func (o *object) ID() uint32 { return o.id }

// Version implements Proxy.
func (o *object) Version() uint32 { return o.version }

// Conn implements Proxy.
func (o *object) Conn() *Conn { return o.conn }

// newProxy makes an unregistered proxy of type T; the id is assigned when a
// request or an event registers it.
func newProxy[T any, PT interface {
	*T
	Proxy
}](c *Conn, version uint32) PT {
	p := PT(new(T))
	o := p.proxy()
	o.conn = c
	o.version = version
	return p
}

// idOf is the wire id of p, 0 for nil.
func idOf[T any, PT interface {
	*T
	Proxy
}](p PT) uint32 {
	if p == nil {
		return 0
	}
	return p.proxy().id
}

// acceptNew reads a server-allocated new_id argument and registers the child
// proxy under it.
func acceptNew[T any, PT interface {
	*T
	Proxy
}](d *decoder, version uint32) PT {
	id := d.newID()
	p := newProxy[T, PT](d.c, version)
	if d.err != nil {
		return p
	}
	if err := d.c.registerServer(id, p); err != nil {
		d.fail(err)
	}
	return p
}

// begin starts a request: it takes the connection's write lock and the
// shared encoder. The caller encodes arguments and calls end. A request the
// object's version lacks or a closed connection mark the encoder failed;
// end then sends nothing.
func (o *object) begin(op uint16, since uint32) *encoder {
	c := o.conn
	c.wmu.Lock()
	e := &c.enc
	e.conn = c
	e.reset(o.id, op)
	if err := c.Err(); err != nil {
		e.setFail(err)
	} else if o.version < since {
		e.setFail(&VersionError{ObjectID: o.id, Have: o.version, Need: since})
	}
	return e
}

// end sends the request and releases the write lock.
func (o *object) end(e *encoder) {
	c := o.conn
	err := e.finish()
	if err == nil {
		err = c.write(e)
	}
	c.wmu.Unlock()
	if err != nil {
		c.fail(err)
	}
}

// destroyed records that the destructor request was sent: later events for
// the object are decoded and dropped until the compositor acknowledges.
func (o *object) destroyed() {
	o.dead.Store(true)
	o.conn.retire(o.id)
}
