package x11

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
)

// Defaults for the limits an untrusted server could otherwise push without bound.
const (
	// DefaultMaxReply is the largest reply or event the connection accepts (256 MiB):
	// enough for a GetImage of a very large screen.
	DefaultMaxReply = 256 << 20
	// DefaultEventQueue is how many undelivered events are kept before the oldest are dropped.
	DefaultEventQueue = 1 << 16

	maxSetupBytes = 4 * 0xffff // the additional-data length is a 16-bit count of words
	maxQueuedFDs  = 64
)

type options struct {
	authority  string
	authName   string
	authData   []byte
	haveAuth   bool
	maxReply   int
	eventQueue int
}

// Option configures Dial and Open.
type Option func(*options)

// WithAuthorityFile reads the authorization cookie from this Xauthority file
// instead of $XAUTHORITY or ~/.Xauthority.
func WithAuthorityFile(path string) Option { return func(o *options) { o.authority = path } }

// WithAuth sends this authorization (normally "MIT-MAGIC-COOKIE-1" and the
// 16-byte cookie) and does not read any Xauthority file.
func WithAuth(name string, data []byte) Option {
	return func(o *options) { o.authName, o.authData, o.haveAuth = name, append([]byte(nil), data...), true }
}

// WithMaxReply bounds the size in bytes of a single reply or event from the
// server. A larger message closes the connection with ErrReplyTooLarge.
func WithMaxReply(n int) Option { return func(o *options) { o.maxReply = n } }

// WithEventQueue sets how many events may wait undelivered. When the queue is
// full the oldest event is dropped and counted (see Conn.Dropped).
func WithEventQueue(n int) Option { return func(o *options) { o.eventQueue = n } }

func newOptions(opts []Option) options {
	o := options{maxReply: DefaultMaxReply, eventQueue: DefaultEventQueue}
	for _, f := range opts {
		f(&o)
	}
	if o.maxReply < 64 {
		o.maxReply = 64
	}
	if o.eventQueue < 1 {
		o.eventQueue = 1
	}
	return o
}

type pending struct {
	seq    uint32
	wantFD bool
	ch     chan pendingResult
}

type pendingResult struct {
	reply *Reply
	err   error
}

// Reply is a raw reply. Data holds the whole message: the 32-byte header
// (byte 0 is 1, byte 1 request-specific, bytes 2-3 the sequence number,
// bytes 4-7 the extra length in words) followed by the extra data.
type Reply struct {
	Data []byte
	// FDs holds the file descriptors that came with the reply, for requests
	// whose replies carry them. The caller owns and must close them.
	FDs []*os.File
}

// Conn is a connection to an X server. It is safe for concurrent use. A
// reader goroutine owned by the Conn matches replies to requests by sequence
// number and queues events; Close stops it.
type Conn struct {
	rw    io.ReadWriteCloser
	fdc   fdConn
	o     byteOrder
	setup *Setup
	opt   options

	wmu    sync.Mutex // serialises writes and sequence number assignment
	seq    uint32     // sequence number of the last request sent
	maxReq uint32     // longest request, in words
	bigReq atomic.Bool

	mu      sync.Mutex // guards pending, err, closed, ids, ext, events
	pending []*pending
	err     error
	done    chan struct{}
	closed  bool

	idNext  uint32
	idFree  []uint32
	idShift uint

	exts   map[string]*ExtInfo
	extEvs []*extEvents

	events  []Event
	evHead  int
	dropped uint64
	ready   chan struct{} // closed and replaced when an event arrives and someone waits
	waiters int

	readDone chan struct{}
}

// Setup returns the server's connection setup data. It must not be modified.
func (c *Conn) Setup() *Setup { return c.setup }

// Screen returns the i-th screen of the setup, or nil if there is none.
func (c *Conn) Screen(i int) *Screen {
	if i < 0 || i >= len(c.setup.Screens) {
		return nil
	}
	return &c.setup.Screens[i]
}

// Dial connects to the display. An empty name means $DISPLAY. Unix-socket
// displays (":0", "unix:0") are reached through /tmp/.X11-unix, trying the
// abstract socket as well; "host:0" connects over TCP port 6000+n, where
// file descriptors cannot be passed. The cookie comes from the Xauthority
// file unless WithAuth is given. The display's ".N" screen suffix is not
// interpreted; pick the screen with Setup().Screens.
func Dial(ctx context.Context, display string, opts ...Option) (*Conn, error) {
	if display == "" {
		display = os.Getenv("DISPLAY")
	}
	if display == "" {
		return nil, errNoDisplay
	}
	d, err := ParseDisplay(display)
	if err != nil {
		return nil, err
	}
	o := newOptions(opts)
	var nd net.Dialer
	var nc net.Conn
	if d.IsLocal() {
		path := "/tmp/.X11-unix/X" + strconv.Itoa(d.Number)
		nc, err = nd.DialContext(ctx, "unix", path)
		if err != nil {
			var err2 error
			nc, err2 = nd.DialContext(ctx, "unix", "@"+path)
			if err2 != nil {
				return nil, err
			}
		}
	} else {
		nc, err = nd.DialContext(ctx, "tcp", net.JoinHostPort(d.Host, strconv.Itoa(6000+d.Number)))
		if err != nil {
			return nil, err
		}
	}
	if !o.haveAuth {
		path := o.authority
		if path == "" {
			path = authFile()
		}
		if e, ok := lookupAuth(path, d); ok {
			o.authName, o.authData, o.haveAuth = e.Name, e.Data, true
		}
	}
	c, err := open(ctx, nc, o)
	if err != nil {
		nc.Close()
		return nil, err
	}
	return c, nil
}

// Open runs the connection setup over an established stream, for transports
// Dial does not know (a pipe, a forwarded socket, a test server). It takes
// ownership of rwc. WithAuth supplies the cookie; Open reads no files.
func Open(ctx context.Context, rwc io.ReadWriteCloser, opts ...Option) (*Conn, error) {
	c, err := open(ctx, rwc, newOptions(opts))
	if err != nil {
		rwc.Close()
		return nil, err
	}
	return c, nil
}

func open(ctx context.Context, rwc io.ReadWriteCloser, o options) (*Conn, error) {
	c := &Conn{rw: rwc, o: binary.LittleEndian, opt: o, done: make(chan struct{}), readDone: make(chan struct{}),
		ready: make(chan struct{}), exts: map[string]*ExtInfo{}}
	if f, ok := rwc.(fdConn); ok {
		c.fdc = f
	}
	st := newStream(c, o.maxReply)

	type result struct {
		s   *Setup
		err error
	}
	rc := make(chan result, 1)
	go func() {
		s, err := c.handshake(st, o)
		rc <- result{s, err}
	}()
	select {
	case r := <-rc:
		if r.err != nil {
			return nil, r.err
		}
		c.setup = r.s
	case <-ctx.Done():
		rwc.Close() // unblocks the handshake goroutine
		<-rc
		return nil, ctx.Err()
	}

	s := c.setup
	if s.ResourceIDMask == 0 {
		return nil, &ProtocolError{What: "setup: empty resource id mask"}
	}
	c.maxReq = uint32(s.MaxRequestLength)
	for m := s.ResourceIDMask; m&1 == 0; m >>= 1 {
		c.idShift++
	}
	go c.readLoop(st)
	c.enableBigRequests(ctx)
	return c, nil
}

func (c *Conn) handshake(st *stream, o options) (*Setup, error) {
	if _, err := c.rw.Write(encodeSetupRequest(o.authName, o.authData)); err != nil {
		return nil, err
	}
	head, err := st.read(8)
	if err != nil {
		return nil, fmt.Errorf("x11: reading setup reply: %w", err)
	}
	n := 4 * int(binary.LittleEndian.Uint16(head[6:]))
	if n > maxSetupBytes {
		return nil, &ProtocolError{What: "setup reply too long"}
	}
	rest, err := st.read(n)
	if err != nil {
		return nil, fmt.Errorf("x11: reading setup reply: %w", err)
	}
	return parseSetup(append(head, rest...), binary.LittleEndian)
}

// Close closes the connection. Pending calls fail with ErrClosed and
// Next returns ErrClosed after the queued events are drained.
func (c *Conn) Close() error {
	c.closeWith(ErrClosed)
	<-c.readDone
	return nil
}

// Done is closed when the connection is closed or lost.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err returns why the connection ended, or nil while it is open.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) closeWith(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.err = err
	pend := c.pending
	c.pending = nil
	close(c.done)
	c.wakeLocked()
	c.mu.Unlock()
	c.rw.Close()
	for _, p := range pend {
		p.ch <- pendingResult{err: err}
	}
}

func (c *Conn) wakeLocked() {
	if c.waiters > 0 {
		close(c.ready)
		c.ready = make(chan struct{})
		c.waiters = 0
	}
}

// ---- sending ----

// submit encodes, numbers and writes one request. If reply is true a
// pending entry is registered so the reader can match the reply.
func (c *Conn) submit(e *encoder, fds []*os.File, reply, wantFD bool) (*pending, error) {
	defer e.release()
	b, err := e.finish(c.bigReq.Load())
	if err != nil {
		return nil, err
	}
	if n := uint32(len(b) / 4); n > c.maxReq {
		return nil, ErrRequestTooLarge
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	c.seq++
	var p *pending
	if reply {
		p = &pending{seq: c.seq, wantFD: wantFD, ch: make(chan pendingResult, 1)}
		c.pending = append(c.pending, p)
	}
	c.mu.Unlock()
	if err := c.write(b, fds); err != nil {
		c.closeWith(err)
		return nil, err
	}
	return p, nil
}

func (c *Conn) write(b []byte, fds []*os.File) error {
	if len(fds) > 0 {
		n, err := c.writeFDs(b, fds)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	for len(b) > 0 {
		n, err := c.rw.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// send submits a request that has no reply. A failure of the request itself
// arrives later as an *Error in the event queue.
func (c *Conn) send(e *encoder) error {
	_, err := c.submit(e, nil, false, false)
	return err
}

// call submits a request and waits for its reply.
func (c *Conn) call(ctx context.Context, e *encoder) (*Reply, error) {
	return c.callFD(ctx, e, nil, false)
}

func (c *Conn) callFD(ctx context.Context, e *encoder, fds []*os.File, wantFD bool) (*Reply, error) {
	// Nothing is sent for a context that is already done: once the request is
	// out, the reply and ctx.Done could both be ready and win at random.
	if err := ctx.Err(); err != nil {
		e.release()
		return nil, err
	}
	p, err := c.submit(e, fds, true, wantFD)
	if err != nil {
		return nil, err
	}
	select {
	case r := <-p.ch:
		return r.reply, r.err
	case <-ctx.Done():
		// The reader still delivers into the buffered channel and drops it.
		return nil, ctx.Err()
	}
}

// Send sends an extension or core request that has no reply. body is what
// follows the 4-byte header (padded to a multiple of four by the library).
func (c *Conn) Send(major, data uint8, body []byte) error {
	e := newRequest(c.o, major, data)
	e.raw(body)
	return c.send(e)
}

// Call sends a request and waits for its reply, honouring ctx. body is what
// follows the 4-byte header. A server error for the request is returned as
// *Error. This is the escape hatch below the typed requests.
func (c *Conn) Call(ctx context.Context, major, data uint8, body []byte) (*Reply, error) {
	e := newRequest(c.o, major, data)
	e.raw(body)
	return c.call(ctx, e)
}

// Sync waits until the server has processed every request sent so far.
// Errors of earlier requests without replies are in the event queue when it
// returns.
func (c *Conn) Sync(ctx context.Context) error {
	e := newRequest(c.o, opGetInputFocus, 0)
	_, err := c.call(ctx, e)
	return err
}

// ---- resource ids ----

// NewID allocates a resource id from this client's range. Use it for the id
// of a window, pixmap, GC, colormap or any other resource before creating it.
// Released ids are reused first.
func (c *Conn) NewID() (uint32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := len(c.idFree); n > 0 {
		id := c.idFree[n-1]
		c.idFree = c.idFree[:n-1]
		return id, nil
	}
	max := c.setup.ResourceIDMask >> c.idShift
	for c.idNext <= max {
		id := c.setup.ResourceIDBase | (c.idNext << c.idShift)
		c.idNext++
		if id != 0 { // 0 is None
			return id, nil
		}
	}
	return 0, ErrIDsExhausted
}

// ReleaseID returns an id for reuse. Call it only after the resource is
// freed or its creation failed.
func (c *Conn) ReleaseID(id uint32) {
	c.mu.Lock()
	c.idFree = append(c.idFree, id)
	c.mu.Unlock()
}

// NewWindowID allocates an id for a window.
func (c *Conn) NewWindowID() (Window, error) { id, err := c.NewID(); return Window(id), err }

// NewPixmapID allocates an id for a pixmap.
func (c *Conn) NewPixmapID() (Pixmap, error) { id, err := c.NewID(); return Pixmap(id), err }

// NewGCID allocates an id for a graphics context.
func (c *Conn) NewGCID() (GC, error) { id, err := c.NewID(); return GC(id), err }

// NewColormapID allocates an id for a colormap.
func (c *Conn) NewColormapID() (Colormap, error) { id, err := c.NewID(); return Colormap(id), err }

// ---- events ----

// Next returns the next event, waiting for one or for ctx. After the
// connection closes it drains what is queued, then returns the reason (ErrClosed).
func (c *Conn) Next(ctx context.Context) (Event, error) {
	for {
		c.mu.Lock()
		if c.evHead < len(c.events) {
			ev := c.popLocked()
			c.mu.Unlock()
			return ev, nil
		}
		if c.closed {
			err := c.err
			c.mu.Unlock()
			return nil, err
		}
		c.waiters++
		ch := c.ready
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Poll returns a queued event without waiting.
func (c *Conn) Poll() (Event, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.evHead < len(c.events) {
		return c.popLocked(), true
	}
	return nil, false
}

func (c *Conn) popLocked() Event {
	ev := c.events[c.evHead]
	c.events[c.evHead] = nil
	c.evHead++
	if c.evHead == len(c.events) {
		c.events, c.evHead = c.events[:0], 0
	}
	return ev
}

// Dropped returns how many events were discarded because the queue was full.
func (c *Conn) Dropped() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dropped
}

func (c *Conn) pushEvent(ev Event) {
	c.mu.Lock()
	if len(c.events)-c.evHead >= c.opt.eventQueue {
		c.popLocked()
		c.dropped++
	}
	if c.evHead > 4096 && c.evHead*2 > len(c.events) {
		n := copy(c.events, c.events[c.evHead:])
		clear(c.events[n:])
		c.events, c.evHead = c.events[:n], 0
	}
	c.events = append(c.events, ev)
	c.wakeLocked()
	c.mu.Unlock()
}

// ---- reading ----

// stream reads whole messages from the connection and queues the file
// descriptors that arrive with them.
type stream struct {
	c          *Conn
	buf        []byte
	start, end int
	fds        []*os.File
	oob        []byte
	maxMsg     int
}

func newStream(c *Conn, maxMsg int) *stream {
	return &stream{c: c, buf: make([]byte, 32<<10), maxMsg: maxMsg}
}

func (s *stream) fill() error {
	if s.start == s.end {
		s.start, s.end = 0, 0
	} else if s.end == len(s.buf) {
		s.end = copy(s.buf, s.buf[s.start:s.end])
		s.start = 0
	}
	n, err := s.c.readInto(s, s.buf[s.end:])
	s.end += n
	if n > 0 {
		return nil
	}
	if err == nil {
		err = io.ErrNoProgress
	}
	return err
}

// peek returns the next n bytes (n ≤ 32 KiB) without consuming them.
func (s *stream) peek(n int) ([]byte, error) {
	for s.end-s.start < n {
		if err := s.fill(); err != nil {
			return nil, err
		}
	}
	return s.buf[s.start : s.start+n], nil
}

func (s *stream) skip(n int) { s.start += n }

// read consumes and returns a copy of n bytes. The copy grows as data
// arrives, so a message that claims a huge length costs only what was sent.
func (s *stream) read(n int) ([]byte, error) {
	out := make([]byte, 0, min(n, 1<<16))
	for len(out) < n {
		if s.start == s.end {
			if err := s.fill(); err != nil {
				return nil, err
			}
		}
		take := min(n-len(out), s.end-s.start)
		out = append(out, s.buf[s.start:s.start+take]...)
		s.start += take
	}
	return out, nil
}

func (s *stream) takeFDs(n int) []*os.File {
	n = min(n, len(s.fds))
	if n <= 0 {
		return nil
	}
	out := append([]*os.File(nil), s.fds[:n]...)
	s.fds = s.fds[n:]
	return out
}

func (s *stream) addFD(f *os.File) {
	if len(s.fds) >= maxQueuedFDs {
		f.Close()
		return
	}
	s.fds = append(s.fds, f)
}

func (c *Conn) readLoop(st *stream) {
	defer close(c.readDone)
	err := c.readMessages(st)
	for _, f := range st.fds {
		f.Close()
	}
	c.closeWith(err)
}

func (c *Conn) readMessages(st *stream) error {
	for {
		hdr, err := st.peek(32)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("x11: server closed the connection: %w", ErrClosed)
			}
			return err
		}
		switch t := hdr[0] & 0x7f; {
		case hdr[0] == 0:
			e := decodeError(hdr, c.o)
			st.skip(32)
			c.deliverError(e)
		case hdr[0] == 1 || t == evGenericEvent:
			extra := int(c.o.Uint32(hdr[4:])) * 4
			total := 32 + extra
			if extra < 0 || total > st.maxMsg || total < 32 {
				return ErrReplyTooLarge
			}
			msg, err := st.read(total)
			if err != nil {
				return err
			}
			if hdr0 := msg[0]; hdr0 == 1 {
				c.deliverReply(st, msg)
			} else {
				c.pushEvent(c.decodeEvent(msg))
			}
		default:
			ev := c.decodeEvent(hdr)
			st.skip(32)
			c.pushEvent(ev)
		}
	}
}

func (c *Conn) deliverError(e *Error) {
	c.annotateError(e)
	c.mu.Lock()
	for i, p := range c.pending {
		if uint16(p.seq) == e.Sequence {
			for _, skipped := range c.pending[:i] {
				skipped.ch <- pendingResult{err: ErrLostReply}
			}
			c.pending = c.pending[i+1:]
			c.mu.Unlock()
			p.ch <- pendingResult{err: e}
			return
		}
	}
	c.mu.Unlock()
	c.pushEvent(e)
}

func (c *Conn) deliverReply(st *stream, msg []byte) {
	seq := c.o.Uint16(msg[2:])
	c.mu.Lock()
	for i, p := range c.pending {
		if uint16(p.seq) == seq {
			for _, skipped := range c.pending[:i] {
				skipped.ch <- pendingResult{err: ErrLostReply}
			}
			c.pending = c.pending[i+1:]
			c.mu.Unlock()
			r := &Reply{Data: msg}
			if p.wantFD {
				r.FDs = st.takeFDs(int(msg[1]))
			}
			p.ch <- pendingResult{reply: r}
			return
		}
	}
	c.mu.Unlock() // a reply nobody waits for (stale after a cancelled call that was already dropped)
}

// decodeEvent turns a 32-byte (or longer, for generic) event message into a typed event.
func (c *Conn) decodeEvent(raw []byte) Event {
	code := raw[0] & 0x7f
	c.mu.Lock()
	exts := c.extEvs
	c.mu.Unlock()
	if code == evGenericEvent {
		for _, x := range exts {
			if x.ge != nil && x.major == raw[1] {
				if ev := x.ge(raw, c.o); ev != nil {
					return ev
				}
			}
		}
		return &UnknownEvent{Code: code, Raw: append([]byte(nil), raw...)}
	}
	for _, x := range exts {
		if x.decode != nil && code >= x.first && int(code) < int(x.first)+x.count {
			if ev := x.decode(code-x.first, raw, c.o); ev != nil {
				return ev
			}
			return &UnknownEvent{Code: code, Raw: append([]byte(nil), raw[:32]...)}
		}
	}
	return decodeCore(raw[:32], c.o)
}

func (c *Conn) annotateError(e *Error) {
	if e.Code < 128 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.extEvs {
		if x.firstError != 0 && uint8(e.Code) >= x.firstError && int(e.Code) < int(x.firstError)+x.errCount {
			e.Extension = x.name
			e.Code = ErrorCode(uint8(e.Code) - x.firstError)
			return
		}
	}
}
