package dbus

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultMaxMessageSize is the largest message a [Conn] accepts or sends
// unless [WithMaxMessageSize] says otherwise: the 32 MiB the reference bus
// enforces, below the specification's 128 MiB.
const DefaultMaxMessageSize = 32 << 20

const (
	busName      = "org.freedesktop.DBus"
	busPath      = ObjectPath("/org/freedesktop/DBus")
	maxQueued    = 1024
	authTimeout  = 25 * time.Second
	handshakeMax = 30 * time.Second
)

type config struct {
	maxMsg     int
	dispatcher func(func())
	anonymous  bool
	noFDs      bool
	onFail     func(error)
}

// Option configures [Dial].
type Option func(*config)

// WithMaxMessageSize limits the size of messages the connection reads and
// writes, up to the specification's 128 MiB. Default [DefaultMaxMessageSize].
func WithMaxMessageSize(n int) Option { return func(c *config) { c.maxMsg = n } }

// WithDispatcher sets the function that receives signal handlers and exported
// method calls, see [Conn.SetDispatcher].
func WithDispatcher(d func(func())) Option { return func(c *config) { c.dispatcher = d } }

// WithAnonymousAuth, when on, lets the connection fall back to the ANONYMOUS
// mechanism when the server rejects EXTERNAL. The default is off.
func WithAnonymousAuth(on bool) Option { return func(c *config) { c.anonymous = on } }

// WithFDs says whether to negotiate unix file descriptor passing. The default
// is on, where the system can pass descriptors.
func WithFDs(on bool) Option { return func(c *config) { c.noFDs = !on } }

// HandlerPanic is the error [WithHandlerFailure] reports for a panic in a
// signal handler or exported method.
type HandlerPanic struct {
	// Value is what the handler passed to panic.
	Value any
	// Stack is the goroutine's stack at the panic.
	Stack []byte
}

// Error implements error.
func (p *HandlerPanic) Error() string { return fmt.Sprintf("dbus: handler panicked: %v", p.Value) }

// WithHandlerFailure makes the connection survive a panicking handler: the
// panic is recovered and reported to f as a [*HandlerPanic], and delivery goes
// on with the next message. Without it a panic in a handler is not recovered
// and ends the program, as any panic on a library goroutine does. f runs on the
// delivery goroutine.
func WithHandlerFailure(f func(error)) Option { return func(c *config) { c.onFail = f } }

// Conn is a connection to a message bus. All methods are safe for concurrent
// use.
type Conn struct {
	nc     net.Conn
	rd     *bufio.Reader
	fdr    *fdRecv
	fdOK   bool
	maxMsg int
	unique string

	serial atomic.Uint32
	wmu    sync.Mutex // serialises writes

	mu      sync.Mutex
	pending map[uint32]chan *Message
	subs    map[uint64]*Subscription
	subSeq  uint64
	objects map[ObjectPath]*object
	portal  portalState
	closed  bool
	err     error

	onFail func(error)
	qmu    sync.Mutex
	qcond  *sync.Cond
	queue  []func()
	disp   func(func())
	done   chan struct{}
	wg     sync.WaitGroup
	rdDone chan struct{}
}

// DialSession connects to the session bus ([SessionAddress]).
func DialSession(ctx context.Context, opts ...Option) (*Conn, error) {
	a, err := SessionAddress()
	if err != nil {
		return nil, err
	}
	return Dial(ctx, a, opts...)
}

// DialSystem connects to the system bus ([SystemAddress]).
func DialSystem(ctx context.Context, opts ...Option) (*Conn, error) {
	return Dial(ctx, SystemAddress(), opts...)
}

// Dial connects to the bus at address, a semicolon-separated list tried in
// order. Supported transports are unix with path= and abstract= (abstract only
// where the OS has them). After the SASL handshake it calls Hello; the unique
// name is available from [Conn.UniqueName]. The context bounds the whole
// handshake; it does not outlive the call.
func Dial(ctx context.Context, address string, opts ...Option) (*Conn, error) {
	cfg := config{maxMsg: DefaultMaxMessageSize}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.maxMsg <= 0 || cfg.maxMsg > MaxMessageLength {
		return nil, invalid("maximum message size %d is outside 1..%d", cfg.maxMsg, MaxMessageLength)
	}
	addrs, err := ParseAddresses(address)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, a := range addrs {
		c, err := dialOne(ctx, a, cfg)
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errors.Join(errs...)
}

func dialOne(ctx context.Context, a Address, cfg config) (*Conn, error) {
	if a.Transport != "unix" {
		return nil, fmt.Errorf("%w: transport %q is not supported (unix only)", ErrAddress, a.Transport)
	}
	var path string
	switch {
	case a.Params["path"] != "":
		path = a.Params["path"]
	case a.Params["abstract"] != "":
		path = "@" + a.Params["abstract"]
	default:
		return nil, fmt.Errorf("%w: unix address needs path= or abstract=", ErrAddress)
	}
	var d net.Dialer
	nc, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAddress, err)
	}
	dl, ok := ctx.Deadline()
	if !ok {
		dl = time.Now().Add(authTimeout)
	}
	_ = nc.SetDeadline(dl)
	fds, err := authenticate(nc, cfg.anonymous, fdSupported && !cfg.noFDs)
	if err != nil {
		nc.Close()
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	c := newConn(nc, fds, cfg)
	hctx, cancel := context.WithTimeout(ctx, handshakeMax)
	defer cancel()
	reply, err := c.Call(hctx, NewMethodCall(busName, busPath, busName, "Hello"))
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("dbus: Hello: %w", err)
	}
	if err := reply.Store(&c.unique); err != nil || c.unique == "" {
		c.Close()
		return nil, fmt.Errorf("dbus: Hello returned no unique name")
	}
	return c, nil
}

func newConn(nc net.Conn, fds bool, cfg config) *Conn {
	c := &Conn{
		nc: nc, fdOK: fds, maxMsg: cfg.maxMsg,
		pending: map[uint32]chan *Message{}, subs: map[uint64]*Subscription{}, objects: map[ObjectPath]*object{},
		disp: cfg.dispatcher, onFail: cfg.onFail, done: make(chan struct{}), rdDone: make(chan struct{}),
	}
	c.qcond = sync.NewCond(&c.qmu)
	var src io.Reader = nc
	if fds {
		if c.fdr = newFDRecv(nc); c.fdr != nil {
			src = c.fdr
		} else {
			c.fdOK = false
		}
	}
	c.rd = bufio.NewReaderSize(src, 64<<10)
	c.wg.Add(2)
	go c.readLoop()
	go c.deliverLoop()
	return c
}

// UniqueName returns the name the bus gave the connection, such as ":1.42".
func (c *Conn) UniqueName() string { return c.unique }

// SupportsFDs reports whether the bus agreed to pass file descriptors.
func (c *Conn) SupportsFDs() bool { return c.fdOK }

// Done is closed when the connection ends, by [Conn.Close] or an I/O error.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err returns the error that ended the connection, nil while it is open and
// after a plain [Conn.Close].
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// SetDispatcher sets the function every signal handler and exported method
// runs through, in arrival order: pass a function that queues its argument on
// the application's UI thread. A nil dispatcher (the default) runs them on a
// goroutine owned by the connection, which may call back into the connection.
// Replies to [Conn.Call] never use the dispatcher.
func (c *Conn) SetDispatcher(d func(func())) {
	c.qmu.Lock()
	c.disp = d
	c.qmu.Unlock()
}

// Dispatcher returns the function set by [Conn.SetDispatcher], or nil.
func (c *Conn) Dispatcher() func(func()) {
	c.qmu.Lock()
	defer c.qmu.Unlock()
	return c.disp
}

// Close ends the connection: pending calls fail with [ErrClosed], and the bus
// releases the connection's names. It is safe to call twice.
func (c *Conn) Close() error { return c.shutdown(nil) }

func (c *Conn) shutdown(cause error) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.err = cause
	c.mu.Unlock()
	close(c.done)
	err := c.nc.Close()
	c.qmu.Lock()
	c.queue = nil
	c.qcond.Broadcast()
	c.qmu.Unlock()
	if c.fdr != nil {
		// The reader goroutine owns fdr; it closes leftovers when it exits.
		go func() { <-c.rdDone; c.fdr.closeAll() }()
	}
	if cause == nil && err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

func (c *Conn) closedErr() error {
	if err := c.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrClosed, err)
	}
	return ErrClosed
}

func (c *Conn) nextSerial() uint32 {
	for {
		if s := c.serial.Add(1); s != 0 {
			return s
		}
	}
}

// Send writes m to the bus. A zero m.Serial is replaced by the next serial of
// the connection. A method call sent this way expects no tracked reply; use
// [Conn.Call] to wait for one. The context bounds the write.
func (c *Conn) Send(ctx context.Context, m *Message) error {
	if m.Serial == 0 {
		m.Serial = c.nextSerial()
	}
	return c.write(ctx, m)
}

func (c *Conn) write(ctx context.Context, m *Message) error {
	if len(m.Files) > MaxFiles {
		return invalid("message carries %d file descriptors, at most %d", len(m.Files), MaxFiles)
	}
	if len(m.Files) > 0 && !c.fdOK {
		return fmt.Errorf("%w: the bus did not agree to pass file descriptors", ErrUnsupported)
	}
	b, err := m.Marshal()
	if err != nil {
		return err
	}
	if len(b) > c.maxMsg {
		return invalid("message of %d bytes exceeds the connection limit %d", len(b), c.maxMsg)
	}
	select {
	case <-c.done:
		return c.closedErr()
	default:
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.nc.SetWriteDeadline(dl)
		defer c.nc.SetWriteDeadline(time.Time{})
	}
	if len(m.Files) > 0 {
		err = writeWithFDs(c.nc, b, m.Files)
	} else {
		_, err = c.nc.Write(b)
	}
	if err != nil {
		// A partial message corrupts the stream: the connection is unusable.
		c.shutdown(err)
		return c.closedErr()
	}
	return nil
}

// Call sends the method call m and waits for its reply. A reply of type error
// is returned as an [*Error]; the context ends the wait with its error. A zero
// Serial is replaced by the next serial of the connection. Calls with
// [FlagNoReplyExpected] are refused: use [Conn.Send].
func (c *Conn) Call(ctx context.Context, m *Message) (*Message, error) {
	if m.Type != TypeMethodCall {
		return nil, invalid("Call needs a method call, got %v", m.Type)
	}
	if m.Flags&FlagNoReplyExpected != 0 {
		return nil, invalid("a call with NoReplyExpected has no reply to wait for; use Send")
	}
	// Nothing is sent for a context that has already ended: a quick reply would
	// otherwise race the cancellation.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.Serial == 0 {
		m.Serial = c.nextSerial()
	}
	ch := make(chan *Message, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	c.pending[m.Serial] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, m.Serial)
		c.mu.Unlock()
	}
	if err := c.write(ctx, m); err != nil {
		forget()
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Type == TypeError {
			e := &Error{Name: r.ErrorName, Body: r.Body}
			if len(r.Body) > 0 {
				e.Text, _ = r.Body[0].(string)
			}
			return nil, e
		}
		return r, nil
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	case <-c.done:
		forget()
		return nil, c.closedErr()
	}
}

// Object is a remote object: a destination and a path on a connection.
type Object struct {
	conn *Conn
	dest string
	path ObjectPath
}

// Object returns a handle for calls to the object at path on the peer dest.
func (c *Conn) Object(dest string, path ObjectPath) *Object {
	return &Object{conn: c, dest: dest, path: path}
}

// Call calls method, written "interface.Member" (the last dot separates the
// member), with args, and waits for the reply.
func (o *Object) Call(ctx context.Context, method string, args ...any) (*Message, error) {
	iface, member := splitMethod(method)
	return o.conn.Call(ctx, NewMethodCall(o.dest, o.path, iface, member, args...))
}

func splitMethod(method string) (iface, member string) {
	for i := len(method) - 1; i >= 0; i-- {
		if method[i] == '.' {
			return method[:i], method[i+1:]
		}
	}
	return "", method
}

func (c *Conn) readLoop() {
	defer c.wg.Done()
	defer close(c.rdDone)
	var hdr [16]byte
	for {
		if _, err := io.ReadFull(c.rd, hdr[:]); err != nil {
			c.shutdown(c.readErr(err))
			return
		}
		n, err := frameLength(hdr[:], c.maxMsg)
		if err != nil {
			c.shutdown(err)
			return
		}
		buf := make([]byte, n)
		copy(buf, hdr[:])
		if _, err := io.ReadFull(c.rd, buf[16:]); err != nil {
			c.shutdown(c.readErr(err))
			return
		}
		m, err := unmarshal(buf, c.maxMsg)
		if err != nil {
			c.shutdown(err)
			return
		}
		if m.nfds > 0 {
			if c.fdr == nil {
				c.shutdown(malformed("message carries file descriptors none were negotiated for"))
				return
			}
			if m.Files, err = c.fdr.take(m.nfds); err != nil {
				c.shutdown(err)
				return
			}
		}
		c.route(m)
	}
}

func (c *Conn) readErr(err error) error {
	select {
	case <-c.done:
		return nil
	default:
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (c *Conn) route(m *Message) {
	switch m.Type {
	case TypeMethodReturn, TypeError:
		c.mu.Lock()
		ch := c.pending[m.ReplySerial]
		delete(c.pending, m.ReplySerial)
		c.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	case TypeSignal:
		c.mu.Lock()
		var hs []func(*Message)
		for id := uint64(1); id <= c.subSeq; id++ {
			if s := c.subs[id]; s != nil && s.rule.Matches(m) {
				hs = append(hs, s.handler)
			}
		}
		c.mu.Unlock()
		for _, h := range hs {
			c.enqueue(func() { h(m) })
		}
	case TypeMethodCall:
		c.enqueue(func() { c.serve(m) })
	}
}

// enqueue hands a task to the delivery goroutine, blocking while 1024 tasks
// wait so a stuck handler cannot make the process buffer without bound.
func (c *Conn) enqueue(t func()) {
	c.qmu.Lock()
	defer c.qmu.Unlock()
	for len(c.queue) >= maxQueued && !c.isClosed() {
		c.qcond.Wait()
	}
	if c.isClosed() {
		return
	}
	if c.onFail != nil {
		inner := t
		t = func() {
			defer func() {
				if p := recover(); p != nil {
					c.onFail(&HandlerPanic{Value: p, Stack: debug.Stack()})
				}
			}()
			inner()
		}
	}
	c.queue = append(c.queue, t)
	c.qcond.Broadcast()
}

func (c *Conn) isClosed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *Conn) deliverLoop() {
	defer c.wg.Done()
	for {
		c.qmu.Lock()
		for len(c.queue) == 0 && !c.isClosed() {
			c.qcond.Wait()
		}
		if c.isClosed() {
			c.qmu.Unlock()
			return
		}
		t := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		d := c.disp
		c.qcond.Broadcast()
		c.qmu.Unlock()
		if d != nil {
			d(t)
		} else {
			t()
		}
	}
}

// Subscription is a registered signal handler.
type Subscription struct {
	conn    *Conn
	id      uint64
	rule    MatchRule
	handler func(*Message)
}

// Subscribe registers handler for the messages that match rule: it asks the
// bus to route them (AddMatch) and calls handler for each, in arrival order,
// through the dispatcher when one is set. A message that matches several
// subscriptions is delivered to each. The message is shared between handlers:
// they must not modify it.
func (c *Conn) Subscribe(ctx context.Context, rule MatchRule, handler func(*Message)) (*Subscription, error) {
	if err := rule.validate(); err != nil {
		return nil, err
	}
	s := &Subscription{conn: c, rule: rule, handler: handler}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closedErr()
	}
	c.subSeq++
	s.id = c.subSeq
	c.subs[s.id] = s
	c.mu.Unlock()
	if _, err := c.Call(ctx, NewMethodCall(busName, busPath, busName, "AddMatch", rule.String())); err != nil {
		c.mu.Lock()
		delete(c.subs, s.id)
		c.mu.Unlock()
		return nil, err
	}
	return s, nil
}

// Close removes the subscription locally and at the bus (RemoveMatch).
func (s *Subscription) Close(ctx context.Context) error {
	c := s.conn
	c.mu.Lock()
	_, ok := c.subs[s.id]
	delete(c.subs, s.id)
	c.mu.Unlock()
	if !ok {
		return nil
	}
	_, err := c.Call(ctx, NewMethodCall(busName, busPath, busName, "RemoveMatch", s.rule.String()))
	return err
}
