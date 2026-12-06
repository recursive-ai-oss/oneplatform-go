//go:build linux

package wayland

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const (
	// serverIDBase is the first object id the compositor allocates; client
	// ids are below it (Wayland protocol, "Wire Format").
	serverIDBase = 0xff000000
	// maxObjects bounds the object table so a hostile compositor cannot
	// grow it without limit by sending new_id events.
	maxObjects = 1 << 20
	// maxTombstones bounds destroyed server-side objects kept so that
	// events already in flight for them can still be decoded and dropped.
	maxTombstones = 256

	readChunk = 8192
	// maxFDsPerRead sizes the control buffer of one recvmsg.
	maxFDsPerRead = 32
)

// Conn is a connection to a Wayland compositor.
//
// Requests (the methods of the generated interface types) may be made from
// any goroutine; each is written to the socket before it returns. Events are
// delivered by Dispatch and Roundtrip, which must be called from one goroutine
// at a time, and handlers run on that goroutine. A handler may make requests
// but must not call Dispatch or Roundtrip.
//
// A failed write or a malformed message is fatal: the connection closes, Err
// reports why, and every later Dispatch returns that error.
type Conn struct {
	sock *net.UnixConn

	wmu sync.Mutex // serialises requests; guards enc
	enc encoder

	mu      sync.RWMutex // guards the object table and err
	client  []Proxy      // client-allocated objects, indexed by id
	server  map[uint32]Proxy
	dead    []uint32 // destroyed server ids, oldest first
	free    []uint32 // released client ids
	live    int
	err     error
	display *Display

	trace   io.Writer
	tracemu sync.Mutex

	dmu  sync.Mutex // serialises Dispatch; guards the read state
	dec  decoder
	rbuf []byte
	r, w int
	fdq  []int
	oob  []byte
}

// Option configures Connect.
type Option func(*dialOptions)

type dialOptions struct {
	trace      io.Writer
	display    string
	runtimeDir string
	hasDisplay bool
	hasRuntime bool
}

// WithDisplay selects the compositor socket instead of $WAYLAND_DISPLAY: an
// absolute path, or a name relative to the runtime directory. It also
// disables $WAYLAND_SOCKET.
func WithDisplay(name string) Option {
	return func(o *dialOptions) { o.display, o.hasDisplay = name, true }
}

// WithRuntimeDir sets the directory relative display names resolve in,
// instead of $XDG_RUNTIME_DIR.
func WithRuntimeDir(dir string) Option {
	return func(o *dialOptions) { o.runtimeDir, o.hasRuntime = dir, true }
}

// WithTrace logs every request and event to w, one line each:
//
//	-> wl_surface@5.commit (8 bytes)
//	<- wl_callback@7.done (12 bytes)
//
// The lines name the object and message and give the message size; argument
// values are not decoded. Writes to w are serialised.
func WithTrace(w io.Writer) Option {
	return func(o *dialOptions) { o.trace = w }
}

// Connect opens a connection to the compositor. Unless WithDisplay is given,
// it first honours $WAYLAND_SOCKET (an inherited, already connected socket
// descriptor, usable once per process), then $WAYLAND_DISPLAY, defaulting to
// "wayland-0". A relative name is looked up in $XDG_RUNTIME_DIR.
func Connect(ctx context.Context, opts ...Option) (*Conn, error) {
	var o dialOptions
	for _, f := range opts {
		f(&o)
	}
	if !o.hasDisplay {
		if s := os.Getenv("WAYLAND_SOCKET"); s != "" {
			c, err := connectFD(s)
			if c != nil {
				c.trace = o.trace
			}
			return c, err
		}
		o.display = os.Getenv("WAYLAND_DISPLAY")
	}
	if o.display == "" {
		o.display = "wayland-0"
	}
	path := o.display
	if !filepath.IsAbs(path) {
		dir := o.runtimeDir
		if !o.hasRuntime {
			dir = os.Getenv("XDG_RUNTIME_DIR")
		}
		if dir == "" {
			return nil, ErrNoRuntimeDir
		}
		path = filepath.Join(dir, path)
	}
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("wayland: connect: %w", err)
	}
	c := NewConn(nc.(*net.UnixConn))
	c.trace = o.trace
	return c, nil
}

func connectFD(s string) (*Conn, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("wayland: WAYLAND_SOCKET=%q is not a descriptor number", s)
	}
	syscall.CloseOnExec(n)
	f := os.NewFile(uintptr(n), "WAYLAND_SOCKET")
	defer f.Close()
	nc, err := net.FileConn(f)
	if err != nil {
		return nil, fmt.Errorf("wayland: WAYLAND_SOCKET: %w", err)
	}
	uc, ok := nc.(*net.UnixConn)
	if !ok {
		nc.Close()
		return nil, errors.New("wayland: WAYLAND_SOCKET is not a unix socket")
	}
	return NewConn(uc), nil
}

// NewConn runs the protocol over an already connected unix stream socket and
// takes ownership of it. Connect is the usual entry point; NewConn serves
// inherited sockets and tests.
func NewConn(sock *net.UnixConn) *Conn {
	c := &Conn{
		sock:   sock,
		server: make(map[uint32]Proxy),
		client: make([]Proxy, 2, 64),
		rbuf:   make([]byte, 2*readChunk),
		oob:    make([]byte, syscall.CmsgSpace(4*maxFDsPerRead)),
	}
	c.enc.conn = c
	c.display = newProxy[Display](c, 1)
	c.display.id = 1
	c.client[1] = c.display
	c.live = 1
	c.display.onError(c.handleError)
	c.display.onDeleteID(c.releaseID)
	return c
}

// Display is wl_display, the root object (id 1) of every connection.
func (c *Conn) Display() *Display { return c.display }

// Err returns the error that ended the connection, or nil while it is usable.
// After Close it is ErrClosed.
func (c *Conn) Err() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.err
}

// Close ends the connection. It is safe to call more than once and from any
// goroutine; a blocked Dispatch returns ErrClosed.
func (c *Conn) Close() error {
	c.fail(ErrClosed)
	if c.dmu.TryLock() {
		c.dropFDs()
		c.dmu.Unlock()
	}
	return nil
}

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
	if c.sock != nil { // nil only in decoder tests
		c.sock.Close()
	}
}

func (c *Conn) dropFDs() {
	for _, fd := range c.fdq {
		closeFD(fd)
	}
	c.fdq = nil
}

func (c *Conn) popFD() (int, bool) {
	if len(c.fdq) == 0 {
		return 0, false
	}
	fd := c.fdq[0]
	c.fdq = c.fdq[1:]
	return fd, true
}

// ---- object table ----

// allocate gives p the lowest-effort fresh client id: a released one if any.
func (c *Conn) allocate(p Proxy) (uint32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live >= maxObjects {
		return 0, ErrTooManyObjects
	}
	var id uint32
	if n := len(c.free); n > 0 {
		id = c.free[n-1]
		c.free = c.free[:n-1]
		c.client[id] = p
	} else {
		id = uint32(len(c.client))
		if id >= serverIDBase {
			return 0, ErrTooManyObjects
		}
		c.client = append(c.client, p)
	}
	c.live++
	p.proxy().id = id
	return id, nil
}

// registerServer files an object the compositor created with a new_id event.
func (c *Conn) registerServer(id uint32, p Proxy) error {
	if id < serverIDBase {
		return fmt.Errorf("%w: server allocated client-range id %d", ErrMalformed, id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.server[id]; dup {
		// The compositor reuses an id once it has processed our destructor
		// request; that id is a tombstone here, not a live object.
		i := slices.Index(c.dead, id)
		if i < 0 {
			return fmt.Errorf("%w: server reused live id %d", ErrMalformed, id)
		}
		c.dead = slices.Delete(c.dead, i, i+1)
		delete(c.server, id)
		c.live--
	}
	if c.live >= maxObjects {
		return ErrTooManyObjects
	}
	c.server[id] = p
	c.live++
	p.proxy().id = id
	return nil
}

func (c *Conn) lookup(id uint32) Proxy {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if id < serverIDBase {
		if int(id) < len(c.client) {
			return c.client[id]
		}
		return nil
	}
	return c.server[id]
}

// retire is called after a destructor request. Client ids stay until the
// compositor sends delete_id; compositor ids have no delete_id, so they
// are kept as bounded tombstones.
func (c *Conn) retire(id uint32) {
	if id < serverIDBase {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dead = append(c.dead, id)
	if len(c.dead) > maxTombstones {
		old := c.dead[0]
		c.dead = c.dead[1:]
		if _, ok := c.server[old]; ok {
			delete(c.server, old)
			c.live--
		}
	}
}

// releaseID handles wl_display.delete_id: the compositor will not use the
// id again, so it may be reused.
func (c *Conn) releaseID(id uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if id < 2 || int(id) >= len(c.client) || c.client[id] == nil {
		return
	}
	c.client[id] = nil
	c.free = append(c.free, id)
	c.live--
}

func (c *Conn) handleError(obj Proxy, code uint32, msg string) {
	pe := &ProtocolError{Code: code, Message: msg}
	if obj != nil {
		pe.ObjectID, pe.Interface = obj.ID(), obj.Interface()
	}
	c.fail(pe)
}

// ---- write ----

func (c *Conn) write(e *encoder) error {
	if c.trace != nil {
		c.traceMsg("->", order.Uint32(e.buf), uint16(order.Uint32(e.buf[4:])), len(e.buf), false)
	}
	var oob []byte
	if len(e.fds) > 0 {
		if len(e.fds) > 253 {
			return errors.New("wayland: too many file descriptors in one request")
		}
		oob = syscall.UnixRights(e.fds...)
	}
	b := e.buf
	for len(b) > 0 {
		n, oobn, err := c.sock.WriteMsgUnix(b, oob, nil)
		if err != nil {
			if cerr := c.Err(); cerr != nil {
				return cerr
			}
			return fmt.Errorf("wayland: write: %w", err)
		}
		_ = oobn
		oob = nil // descriptors travel with the first byte only
		b = b[n:]
	}
	return nil
}

// ---- read and dispatch ----

// Dispatch waits for the compositor, then delivers every complete event that
// has arrived to its handler. It returns nil after delivering at least one
// event, ctx.Err() if the context ends first (the connection stays usable),
// or the error that closed the connection (a *ProtocolError, ErrDisconnected,
// ErrMalformed, ErrClosed, a write failure).
func (c *Conn) Dispatch(ctx context.Context) error {
	c.dmu.Lock()
	defer c.dmu.Unlock()
	if err := c.Err(); err != nil {
		c.dropFDs()
		return err
	}
	for {
		n, err := c.drain()
		if err != nil {
			c.fail(err)
			c.dropFDs()
			return c.Err()
		}
		if n > 0 {
			if err := c.Err(); err != nil { // a handler or wl_display.error ended it
				c.dropFDs()
				return err
			}
			return nil
		}
		if err := c.fill(ctx); err != nil {
			if cerr := ctx.Err(); cerr != nil && errors.Is(err, cerr) {
				return err
			}
			c.fail(err)
			c.dropFDs()
			return c.Err()
		}
	}
}

// Roundtrip sends wl_display.sync and dispatches events until the compositor
// answers, so every request made before it has been processed and its
// resulting events delivered. Same goroutine rules as Dispatch.
func (c *Conn) Roundtrip(ctx context.Context) error {
	done := false
	cb := c.display.Sync()
	cb.OnDone(func(uint32) { done = true })
	for !done {
		if err := c.Dispatch(ctx); err != nil {
			return err
		}
	}
	return nil
}

// fill reads once from the socket, appending bytes to rbuf and descriptors
// to fdq. It blocks until data arrives or ctx ends.
func (c *Conn) fill(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.r == c.w {
		c.r, c.w = 0, 0
	} else if c.r > 0 && len(c.rbuf)-c.w < readChunk {
		c.w = copy(c.rbuf, c.rbuf[c.r:c.w])
		c.r = 0
	}
	if len(c.rbuf)-c.w < readChunk {
		nb := make([]byte, 2*len(c.rbuf))
		c.w = copy(nb, c.rbuf[c.r:c.w])
		c.rbuf, c.r = nb, 0
	}
	buf := c.rbuf

	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		c.sock.SetReadDeadline(time.Unix(1, 0))
	})
	n, oobn, flags, _, err := c.sock.ReadMsgUnix(buf[c.w:], c.oob)
	if n < 0 {
		n = 0
	}
	if !stop() {
		<-stopped
		c.sock.SetReadDeadline(time.Time{})
	}
	if oobn > 0 {
		if perr := c.takeFDs(c.oob[:oobn]); perr != nil {
			return perr
		}
	}
	if flags&syscall.MSG_CTRUNC != 0 {
		return fmt.Errorf("%w: control data truncated", ErrMalformed)
	}
	c.w += n
	if err != nil {
		switch {
		case n > 0:
			return nil // report on the next read
		case errors.Is(err, io.EOF):
			return disconnectError{eof: io.EOF}
		case errors.Is(err, os.ErrDeadlineExceeded) && ctx.Err() != nil:
			return ctx.Err()
		case c.Err() != nil:
			return c.Err()
		}
		return fmt.Errorf("wayland: read: %w", err)
	}
	if n == 0 && oobn == 0 {
		return disconnectError{eof: io.EOF}
	}
	return nil
}

func (c *Conn) takeFDs(oob []byte) error {
	msgs, err := syscall.ParseSocketControlMessage(oob)
	if err != nil {
		return fmt.Errorf("%w: control data: %v", ErrMalformed, err)
	}
	for _, m := range msgs {
		fds, err := syscall.ParseUnixRights(&m)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			syscall.CloseOnExec(fd)
			if len(c.fdq) >= maxQueuedFDs {
				closeFD(fd)
				return fmt.Errorf("%w: more than %d unclaimed descriptors", ErrMalformed, maxQueuedFDs)
			}
			c.fdq = append(c.fdq, fd)
		}
	}
	return nil
}

// drain delivers every complete message in the buffer and reports how many.
func (c *Conn) drain() (int, error) {
	n := 0
	for c.w-c.r >= headerSize {
		if err := c.Err(); err != nil {
			return n, err
		}
		id := order.Uint32(c.rbuf[c.r:])
		w := order.Uint32(c.rbuf[c.r+4:])
		size, op := int(w>>16), uint16(w)
		if size < headerSize || size%4 != 0 {
			return n, fmt.Errorf("%w: message size %d", ErrMalformed, size)
		}
		if c.w-c.r < size {
			break
		}
		body := c.rbuf[c.r+headerSize : c.r+size]
		c.r += size
		if err := c.deliver(id, op, body); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (c *Conn) deliver(id uint32, op uint16, body []byte) error {
	p := c.lookup(id)
	if p == nil {
		return fmt.Errorf("%w: event for unknown object %d", ErrMalformed, id)
	}
	if c.trace != nil {
		c.traceMsg("<-", id, op, len(body)+headerSize, true)
	}
	// One decoder per connection: Dispatch is serialised, and a decoder
	// created here would escape through the interface call.
	c.dec = decoder{b: body, c: c}
	return p.dispatch(op, &c.dec)
}

func (c *Conn) traceMsg(dir string, id uint32, op uint16, size int, event bool) {
	iface, name := "?", ""
	if p := c.lookup(id); p != nil {
		iface, name = p.Interface(), p.opName(event, op)
	}
	if name == "" {
		name = "op" + strconv.Itoa(int(op))
	}
	c.tracemu.Lock()
	fmt.Fprintf(c.trace, "%s %s@%d.%s (%d bytes)\n", dir, iface, id, name, size)
	c.tracemu.Unlock()
}
