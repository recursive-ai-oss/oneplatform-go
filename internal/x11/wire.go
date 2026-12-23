package x11

import (
	"encoding/binary"
	"sync"
)

// encoder builds one request. Requests are encoded outside the connection's
// write lock, so only the sequence number assignment is serialised.
type encoder struct {
	b []byte
	o byteOrder
}

var encPool = sync.Pool{New: func() any { return &encoder{b: make([]byte, 0, 256)} }}

// newRequest starts a request with the given major opcode and the header's
// second byte (the minor opcode of an extension request, or request-specific
// data of a core request). The length field is filled in by finish.
func newRequest(o byteOrder, major, data uint8) *encoder {
	e := encPool.Get().(*encoder)
	e.o = o
	e.b = append(e.b[:0], major, data, 0, 0)
	return e
}

func (e *encoder) release() {
	if cap(e.b) > 1<<16 {
		return // do not pin big buffers (PutImage payloads) in the pool
	}
	encPool.Put(e)
}

func (e *encoder) u8(v uint8)   { e.b = append(e.b, v) }
func (e *encoder) u16(v uint16) { e.b = e.o.AppendUint16(e.b, v) }
func (e *encoder) u32(v uint32) { e.b = e.o.AppendUint32(e.b, v) }
func (e *encoder) u64(v uint64) { e.b = e.o.AppendUint64(e.b, v) }
func (e *encoder) i16(v int16)  { e.u16(uint16(v)) }
func (e *encoder) bool(v bool) {
	if v {
		e.u8(1)
	} else {
		e.u8(0)
	}
}
func (e *encoder) raw(p []byte) { e.b = append(e.b, p...) }
func (e *encoder) zero(n int) {
	for range n {
		e.b = append(e.b, 0)
	}
}

// padTo4 pads the request body to a multiple of four bytes.
func (e *encoder) padTo4() { e.zero(pad4(len(e.b)) - len(e.b)) }

// finish pads the request and writes its length. A request longer than 65535
// units uses the BIG-REQUESTS form: a zero length field followed by a 32-bit
// length that counts the extra word.
func (e *encoder) finish(big bool) ([]byte, error) {
	e.padTo4()
	n := len(e.b) / 4
	if n <= 0xffff {
		e.o.PutUint16(e.b[2:], uint16(n))
		return e.b, nil
	}
	if !big {
		return nil, ErrRequestTooLarge
	}
	e.b = append(e.b, 0, 0, 0, 0)
	copy(e.b[8:], e.b[4:len(e.b)-4])
	e.o.PutUint16(e.b[2:], 0)
	e.o.PutUint32(e.b[4:], uint32(n+1))
	return e.b, nil
}

func pad4(n int) int { return (n + 3) &^ 3 }

// reader decodes fields from a received message. Every accessor returns zero
// beyond the end and records the overrun, so a truncated message from a
// misbehaving server becomes an error value rather than a panic.
type reader struct {
	b   []byte
	o   byteOrder
	bad bool
}

func (r *reader) ok(off, n int) bool {
	if off < 0 || n < 0 || off > len(r.b) || n > len(r.b)-off {
		r.bad = true
		return false
	}
	return true
}

func (r *reader) u8(off int) uint8 {
	if !r.ok(off, 1) {
		return 0
	}
	return r.b[off]
}
func (r *reader) u16(off int) uint16 {
	if !r.ok(off, 2) {
		return 0
	}
	return r.o.Uint16(r.b[off:])
}
func (r *reader) i16(off int) int16 { return int16(r.u16(off)) }
func (r *reader) u32(off int) uint32 {
	if !r.ok(off, 4) {
		return 0
	}
	return r.o.Uint32(r.b[off:])
}
func (r *reader) i32(off int) int32 { return int32(r.u32(off)) }
func (r *reader) u64(off int) uint64 {
	if !r.ok(off, 8) {
		return 0
	}
	return r.o.Uint64(r.b[off:])
}

// slice returns a copy of n bytes at off.
func (r *reader) slice(off, n int) []byte {
	if !r.ok(off, n) {
		return nil
	}
	return append([]byte(nil), r.b[off:off+n]...)
}

// u32s reads n 32-bit values at off. The count is checked against the
// remaining bytes before anything is allocated.
func (r *reader) u32s(off, n int) []uint32 {
	if n < 0 || !r.ok(off, n*4) || n > len(r.b)/4 {
		r.bad = true
		return nil
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = r.o.Uint32(r.b[off+4*i:])
	}
	return out
}

func (r *reader) u64s(off, n int) []uint64 {
	if n < 0 || n > len(r.b)/8 || !r.ok(off, n*8) {
		r.bad = true
		return nil
	}
	out := make([]uint64, n)
	for i := range out {
		out[i] = r.o.Uint64(r.b[off+8*i:])
	}
	return out
}

func (r *reader) err(what string) error {
	if r.bad {
		return &ProtocolError{What: what + ": message too short for its declared contents"}
	}
	return nil
}

// byteOrder is the server byte order with append helpers; it is
// binary.LittleEndian or binary.BigEndian.
type byteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}
