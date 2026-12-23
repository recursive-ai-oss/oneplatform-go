//go:build linux

package wayland

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"syscall"
)

// Wire format limits. The header's size field is 16 bits wide and counts the
// header itself (Wayland protocol, "Wire Format").
const (
	headerSize     = 8
	maxMessageSize = 1<<16 - 1
	// maxQueuedFDs bounds descriptors received but not yet claimed by a
	// message. A message carries a handful at most; the kernel allows 253
	// per sendmsg.
	maxQueuedFDs = 256
)

var order = binary.NativeEndian

// Fixed is a signed 24.8 fixed-point number, the protocol's "fixed" argument.
type Fixed int32

// FixedFromFloat converts f to the nearest representable Fixed, saturating at
// the range limits. NaN converts to zero.
func FixedFromFloat(f float64) Fixed {
	f = math.Round(f * 256)
	switch {
	case f != f:
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return Fixed(f)
}

// FixedFromInt converts n to Fixed, saturating at the range limits.
func FixedFromInt(n int) Fixed {
	switch {
	case n >= 1<<23:
		return math.MaxInt32
	case n < -(1 << 23):
		return math.MinInt32
	}
	return Fixed(n << 8)
}

// Float64 returns f as a float64.
func (f Fixed) Float64() float64 { return float64(f) / 256 }

// Int returns f truncated toward zero.
func (f Fixed) Int() int { return int(f) / 256 }

// encoder builds one request. The connection owns a single encoder guarded by
// its write lock; generated request methods take it with begin and release it
// with end.
type encoder struct {
	buf  []byte
	fds  []int
	fail error
	conn *Conn
}

func (e *encoder) reset(id uint32, op uint16) {
	e.buf = append(e.buf[:0], 0, 0, 0, 0, 0, 0, 0, 0)
	order.PutUint32(e.buf, id)
	// The size half of word 2 is patched by finish.
	order.PutUint32(e.buf[4:], uint32(op))
	e.fds = e.fds[:0]
	e.fail = nil
}

func (e *encoder) u32(v uint32) { e.buf = order.AppendUint32(e.buf, v) }
func (e *encoder) i32(v int32)  { e.buf = order.AppendUint32(e.buf, uint32(v)) }
func (e *encoder) fixed(v Fixed) {
	e.buf = order.AppendUint32(e.buf, uint32(v))
}

// str encodes a string argument: length including the NUL, the bytes, the
// NUL, padding to 4 bytes.
func (e *encoder) str(s string) { e.strN(s, false) }

// strN is str for arguments marked allow-null, where "" is sent as null.
func (e *encoder) strN(s string, null bool) {
	if null && s == "" {
		e.u32(0)
		return
	}
	if len(s) > maxMessageSize {
		e.setFail(ErrMessageTooLarge)
		return
	}
	e.u32(uint32(len(s) + 1))
	e.buf = append(e.buf, s...)
	e.buf = append(e.buf, 0)
	e.pad()
}

func (e *encoder) array(b []byte) {
	if len(b) > maxMessageSize {
		e.setFail(ErrMessageTooLarge)
		return
	}
	e.u32(uint32(len(b)))
	e.buf = append(e.buf, b...)
	e.pad()
}

func (e *encoder) pad() {
	for len(e.buf)%4 != 0 {
		e.buf = append(e.buf, 0)
	}
}

func (e *encoder) object(p Proxy) {
	if p == nil {
		e.u32(0)
		return
	}
	e.u32(p.proxy().id)
}

func (e *encoder) fd(f *os.File) {
	if f == nil {
		e.setFail(errors.New("wayland: nil file passed as fd argument"))
		return
	}
	rc, err := f.SyscallConn()
	if err != nil {
		e.setFail(fmt.Errorf("wayland: fd argument: %w", err))
		return
	}
	var fd int = -1
	if err := rc.Control(func(v uintptr) { fd = int(v) }); err != nil || fd < 0 {
		e.setFail(fmt.Errorf("wayland: fd argument is closed"))
		return
	}
	e.fds = append(e.fds, fd)
}

// newID allocates an id for child, registers it and writes the id. Called
// while the write lock is held so ids reach the compositor in allocation
// order, which libwayland-style servers require.
func (e *encoder) newID(child Proxy) {
	if e.fail != nil {
		return
	}
	id, err := e.conn.allocate(child)
	if err != nil {
		e.setFail(err)
		return
	}
	e.u32(id)
}

func (e *encoder) setFail(err error) {
	if e.fail == nil {
		e.fail = err
	}
}

func (e *encoder) finish() error {
	if e.fail != nil {
		return e.fail
	}
	if len(e.buf) > maxMessageSize {
		return ErrMessageTooLarge
	}
	w := order.Uint32(e.buf[4:]) | uint32(len(e.buf))<<16
	order.PutUint32(e.buf[4:], w)
	return nil
}

// decoder reads the arguments of one event. Errors are sticky: after the
// first, every method returns a zero value, and done reports the error.
type decoder struct {
	b   []byte
	c   *Conn
	err error
}

func (d *decoder) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

func (d *decoder) u32() uint32 {
	if d.err != nil || len(d.b) < 4 {
		d.fail(errShort)
		return 0
	}
	v := order.Uint32(d.b)
	d.b = d.b[4:]
	return v
}

func (d *decoder) i32() int32    { return int32(d.u32()) }
func (d *decoder) fixed() Fixed  { return Fixed(d.u32()) }
func (d *decoder) newID() uint32 { return d.u32() }

// blob reads a length-prefixed, 4-byte-padded byte run.
func (d *decoder) blob() []byte {
	n := d.u32()
	if d.err != nil {
		return nil
	}
	padded := (uint64(n) + 3) &^ 3
	if padded > uint64(len(d.b)) {
		d.fail(errShort)
		return nil
	}
	v := d.b[:n]
	d.b = d.b[padded:]
	return v
}

func (d *decoder) array() []byte {
	v := d.blob()
	if len(v) == 0 {
		return nil
	}
	return append([]byte(nil), v...)
}

// str reads a string. A zero length is null (allowed or not, it decodes to
// ""); otherwise the last byte must be NUL.
func (d *decoder) str() string {
	v := d.blob()
	if d.err != nil || len(v) == 0 {
		return ""
	}
	if v[len(v)-1] != 0 {
		d.fail(fmt.Errorf("%w: string without terminator", errMalformed))
		return ""
	}
	return string(v[:len(v)-1])
}

// object resolves an object argument. Zero and ids the client no longer
// knows (it destroyed the object while the event was in flight) give nil.
func (d *decoder) object() Proxy {
	id := d.u32()
	if d.err != nil || id == 0 {
		return nil
	}
	return d.c.lookup(id)
}

func (d *decoder) fd() *os.File {
	if d.err != nil {
		return nil
	}
	fd, ok := d.c.popFD()
	if !ok {
		d.fail(fmt.Errorf("%w: message names a file descriptor that did not arrive", errMalformed))
		return nil
	}
	return os.NewFile(uintptr(fd), "wayland-fd")
}

// done checks that the whole body was consumed.
func (d *decoder) done() error {
	if d.err != nil {
		return d.err
	}
	if len(d.b) != 0 {
		return fmt.Errorf("%w: %d unread bytes in event", errMalformed, len(d.b))
	}
	return nil
}

// closeFiles releases descriptors of events nobody handled.
func closeFiles(fs ...*os.File) {
	for _, f := range fs {
		if f != nil {
			f.Close()
		}
	}
}

func closeFD(fd int) { syscall.Close(fd) }
