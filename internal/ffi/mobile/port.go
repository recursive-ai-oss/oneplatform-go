// Package mobile carries the conversation between Go and the threads that
// Android and iOS own.
//
// Go code never runs on a thread the platform created: such a thread has no Go
// g, its thread register belongs to the C library, and Go cannot adopt it
// without cgo. Instead the platform thread runs a small assembly loop that
// reports each callback to Go through a pipe and then performs the C calls Go
// asks for until Go tells it to return. A callback that arrives while such a
// call is in progress is reported the same way and served before the call's
// result, so callbacks nest as they would in C.
package mobile

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// Sizes of the two fixed-size messages. Both are far below PIPE_BUF, so a pipe
// never splits or interleaves them.
const (
	// MessageSize is the size of a message from the platform thread: a kind and
	// seven 64-bit words.
	MessageSize = 8 * 8
	// CommandSize is the size of a command to the platform thread: an
	// operation, a function address, eight integer and eight floating-point
	// argument registers.
	CommandSize = 18 * 8
)

// Result is the kind of a message that answers a call. Callback kinds are not
// negative.
const Result = -1

// Operations of a command.
const (
	opReturn = 0
	opCall   = 1
)

// Event is one callback from the platform.
type Event struct {
	// Kind says which callback; its values belong to the platform package.
	Kind int
	// Args are the callback's first four integer arguments.
	Args [4]uintptr
}

// Value is what a C function left in its result registers.
type Value struct {
	// R is the integer or pointer result.
	R uintptr
	// F0 and F1 are the first two floating-point result registers. A float
	// result is in the low 32 bits of F0; read it with Float32.
	F0, F1 float64
}

// Float32 reads the result of a function returning a C float.
func (v Value) Float32() float32 { return math.Float32frombits(uint32(math.Float64bits(v.F0))) }

// Port is the Go end of one platform thread. It is not safe for concurrent use:
// Serve and the handler it calls own it.
type Port struct {
	r      io.Reader
	w      io.Writer
	handle func(Event) uintptr
}

// NewPort returns a port that reads messages from r and writes commands to w.
// handle runs for every callback, on the goroutine that called Serve, and its
// result is what the callback returns to the platform.
func NewPort(r io.Reader, w io.Writer, handle func(Event) uintptr) *Port {
	return &Port{r: r, w: w, handle: handle}
}

// Serve answers callbacks until the pipe fails. It returns nil when the pipe is
// closed between messages.
func (p *Port) Serve() (err error) {
	defer func() {
		if x := recover(); x != nil {
			f, ok := x.(failure)
			if !ok {
				panic(x)
			}
			err = f.err
			if errors.Is(err, io.EOF) {
				err = nil
			}
		}
	}()
	for {
		m := p.read()
		if m.kind == Result {
			return errors.New("mobile: result without a call")
		}
		p.dispatch(m)
	}
}

// Call runs the C function at fn on the platform thread and returns its result
// registers. At most eight integer and eight floating-point arguments are
// passed, all in registers, so fn must not be variadic. It may only be used by
// the handler given to NewPort, while the platform thread waits for it.
func (p *Port) Call(fn uintptr, ints []uintptr, floats []float64) Value {
	if fn == 0 {
		panic("mobile: call of a nil function")
	}
	if len(ints) > 8 || len(floats) > 8 {
		panic("mobile: too many arguments")
	}
	var c [CommandSize]byte
	put(c[:], 0, opCall)
	put(c[:], 1, uint64(fn))
	for i, v := range ints {
		put(c[:], 2+i, uint64(v))
	}
	for i, v := range floats {
		put(c[:], 10+i, math.Float64bits(v))
	}
	p.write(c[:])
	for {
		m := p.read()
		if m.kind == Result {
			return Value{
				R:  uintptr(m.words[0]),
				F0: math.Float64frombits(m.words[1]),
				F1: math.Float64frombits(m.words[2]),
			}
		}
		p.dispatch(m)
	}
}

type message struct {
	kind  int
	words [7]uint64
}

// failure carries a pipe error out of nested calls to Serve. Nothing can
// continue without the platform thread, so there is no value to return from
// Call.
type failure struct{ err error }

func (p *Port) read() message {
	var b [MessageSize]byte
	if _, err := io.ReadFull(p.r, b[:]); err != nil {
		panic(failure{err})
	}
	m := message{kind: int(int64(binary.LittleEndian.Uint64(b[:])))}
	for i := range m.words {
		m.words[i] = binary.LittleEndian.Uint64(b[8+8*i:])
	}
	return m
}

func (p *Port) write(b []byte) {
	if _, err := p.w.Write(b); err != nil {
		panic(failure{err})
	}
}

func (p *Port) dispatch(m message) {
	e := Event{Kind: m.kind}
	for i := range e.Args {
		e.Args[i] = uintptr(m.words[i])
	}
	ret := p.handle(e)
	var c [CommandSize]byte
	put(c[:], 0, opReturn)
	put(c[:], 1, uint64(ret))
	p.write(c[:])
}

func put(b []byte, word int, v uint64) { binary.LittleEndian.PutUint64(b[8*word:], v) }
