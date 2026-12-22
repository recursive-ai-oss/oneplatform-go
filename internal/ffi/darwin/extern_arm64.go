//go:build darwin && !ios && arm64

package darwin

import (
	"context"
	"errors"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

//go:cgo_import_dynamic opdl_retain objc_retain "/usr/lib/libobjc.A.dylib"

func plainfAddr() uintptr
func captureObjectsAddr() uintptr
func captureFlagAddr() uintptr

// plainFloats is a call with floating-point registers and no callbacks, for
// threads other than the main one. At most eight integer arguments.
func plainFloats(fn uintptr, ints []uintptr, flts []float64) result {
	f := plainFrames.Get().(*frame)
	*f = frame{fn: fn}
	copy(f.ints[:], ints)
	for i, v := range flts {
		f.flts[i] = math.Float64bits(v)
	}
	var p runtime.Pinner
	p.Pin(f)
	syscall3(plainfAddr(), uintptr(unsafe.Pointer(f)), 0, 0)
	p.Unpin()
	r := result{r0: f.r0, r1: f.r1, f: [4]float64{
		math.Float64frombits(f.f[0]), math.Float64frombits(f.f[1]),
		math.Float64frombits(f.f[2]), math.Float64frombits(f.f[3])}}
	plainFrames.Put(f)
	return r
}

// Floats calls a C function like [Func] and returns its floating-point result
// registers, for functions that answer a CGFloat, CGPoint or CGRect.
func Floats(name string, args []uintptr, floats ...float64) [4]float64 {
	fn := symbol(name)
	if fn == 0 {
		return [4]float64{}
	}
	return invoke(fn, args, floats).f
}

// Symbol returns the address of an exported symbol of a loaded library, 0 if
// there is none.
func Symbol(name string) uintptr { return symbol(name) }

// LoadFramework loads a system framework by name, for example "Carbon".
func LoadFramework(name string) error {
	if err := Load(); err != nil {
		return err
	}
	return open("/System/Library/Frameworks/" + name + ".framework/" + name)
}

// Buffer pins b and calls fn with its address, for C parameters that point at
// memory: structures, arrays and results written by the callee. b must not be
// empty, and C must not keep the address after fn returns.
func Buffer(b []byte, fn func(p uintptr)) {
	var pin runtime.Pinner
	pin.Pin(&b[0])
	defer pin.Unpin()
	fn(uintptr(unsafe.Pointer(&b[0])))
}

// blockLiteral is the layout of a block object (Clang "Block Implementation
// Specification"), followed by what a capture block keeps.
type blockLiteral struct {
	isa   uintptr
	flags int32
	//lint:ignore U1000 part of the block layout the system reads
	reserved int32
	invoke   uintptr
	desc     *blockDescriptor
	a, b     uintptr
	done     uint64
}

type blockDescriptor struct{ reserved, size uintptr }

// BLOCK_IS_GLOBAL: copying and releasing the block do nothing, so its memory
// stays ours.
const blockIsGlobal = 1 << 28

var (
	blockDesc = &blockDescriptor{size: unsafe.Sizeof(blockLiteral{})}

	externMu sync.Mutex
	blocks   = map[uintptr]func(*Call){}
	cfuncs   = map[uintptr]func(*Call){}
	// Blocks and tokens are never freed: the system may call a block long
	// after the request that carried it.
	externPins runtime.Pinner
	externKeep []any
)

func newBlock(invoke uintptr) (*blockLiteral, error) {
	isa := symbol("_NSConcreteGlobalBlock")
	if isa == 0 {
		return nil, errors.New("darwin: no block runtime")
	}
	b := &blockLiteral{isa: isa, flags: blockIsGlobal, invoke: invoke, desc: blockDesc}
	externMu.Lock()
	defer externMu.Unlock()
	externPins.Pin(b)
	externPins.Pin(blockDesc)
	externKeep = append(externKeep, b)
	return b, nil
}

// NewBlock returns a block that runs do on the main thread. It is only for
// blocks the system calls on the main thread while one of our calls is in
// progress; elsewhere the call does nothing. Read the block's parameters with
// [Call.Arg]. A block lives as long as the process, so make one per kind of
// event, not one per request.
func NewBlock(do func(*Call)) (uintptr, error) {
	b, err := newBlock(callbackAddr())
	if err != nil {
		return 0, err
	}
	p := uintptr(unsafe.Pointer(b))
	externMu.Lock()
	blocks[p] = do
	externMu.Unlock()
	return p, nil
}

// Capture is a completion block of two parameters that any thread may call. It
// keeps the parameters for the Go side to collect.
type Capture struct{ b *blockLiteral }

// NewCapture returns a capture block for a completion handler taking two
// objects, or with flag set a BOOL and an object. Objects are retained and
// belong to the caller. A capture block serves one completion and is not
// freed.
func NewCapture(flag bool) (Capture, error) {
	fn := captureObjectsAddr()
	if flag {
		fn = captureFlagAddr()
	}
	b, err := newBlock(fn)
	return Capture{b}, err
}

// Block is the address to pass as the completion handler.
func (c Capture) Block() uintptr { return uintptr(unsafe.Pointer(c.b)) }

// Poll returns the parameters once the block has been called.
func (c Capture) Poll() (a, b uintptr, ok bool) {
	if atomic.LoadUint64(&c.b.done) == 0 {
		return 0, 0, false
	}
	return c.b.a, c.b.b, true
}

// Wait polls until the block is called or ctx ends. idle, when not nil, runs
// between polls in place of sleeping; the main thread uses it to keep the run
// loop turning.
func (c Capture) Wait(ctx context.Context, idle func()) (a, b uintptr, err error) {
	for {
		if a, b, ok := c.Poll(); ok {
			return a, b, nil
		}
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		if idle != nil {
			idle()
		} else {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// CallBlock calls a block the system handed to us, with its parameters.
func CallBlock(block uintptr, args ...uintptr) {
	if block == 0 {
		return
	}
	if fn := (*[3]uintptr)(foreign(block))[2]; fn != 0 {
		invoke(fn, append([]uintptr{block}, args...), nil)
	}
}

// CFunc is a Go function C can call through a function pointer that takes a
// user-data pointer as its third parameter.
type CFunc struct{ Fn, Data uintptr }

// NewCFunc returns a C function running do, on the main thread only, for
// callbacks of the form f(a, b, void *userData): register Fn with Data as the
// user data. Read the parameters with [Call.CArg] and set the result with
// [Call.Return].
func NewCFunc(do func(*Call)) (CFunc, error) {
	// A mapping of its own gives an address no other parameter can equal.
	mem, err := syscall.Mmap(-1, 0, 1, syscall.PROT_NONE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		return CFunc{}, err
	}
	data := uintptr(unsafe.Pointer(&mem[0]))
	externMu.Lock()
	cfuncs[data] = do
	externMu.Unlock()
	return CFunc{Fn: callbackAddr(), Data: data}, nil
}

// Arg returns the i-th parameter of a block, i from 0 to 6.
func (c *Call) Arg(i int) uintptr { return c.args.x[1+i] }

// CArg returns the i-th parameter of a C function, i from 0 to 7.
func (c *Call) CArg(i int) uintptr { return c.args.x[i] }

// serveExtern handles a callback of a block or a C function.
func serveExtern(s *saved) bool {
	externMu.Lock()
	fn := blocks[s.x[0]]
	if fn == nil {
		fn = cfuncs[s.x[2]]
	}
	externMu.Unlock()
	if fn == nil {
		return false
	}
	c := &Call{Self: s.x[0], args: *s}
	fn(c)
	*s = c.ret
	return true
}
