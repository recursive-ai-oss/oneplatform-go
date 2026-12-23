//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

//go:cgo_import_dynamic opdl_dlopen dlopen "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic opdl_dlsym dlsym "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic opdl_pthread_main_np pthread_main_np "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic _ _ "/usr/lib/libSystem.B.dylib"

// syscall3 is package syscall's three-argument C call: it enters the system
// call state, switches to the thread's system stack and calls fn with the C
// ABI. The linkname is one the Go runtime keeps for external callers.
//
//go:linkname syscall3 syscall.syscall
func syscall3(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

func enterAddr() uintptr
func resumeAddr() uintptr
func plainAddr() uintptr
func callbackAddr() uintptr
func callbackStretAddr() uintptr
func dlopenAddr() uintptr
func dlsymAddr() uintptr
func mainThreadAddr() uintptr

// current is the frame whose C code is running; the callback entry reads it.
var current uintptr

// stackLo and stackHi bound the C stack; a callback arriving on any other
// stack is answered with zero.
//
//lint:ignore U1000 the callback entry reads them in assembly
var stackLo, stackHi uintptr

const (
	stackSize = 16 << 20
	guardSize = 64 << 10
	maxDepth  = 64
)

var (
	// frames holds one pinned frame per nesting depth; main thread only.
	frames []*frame
	depth  int
	pins   runtime.Pinner

	stackOnce sync.Once
	stackErr  error
)

func initStack() error {
	stackOnce.Do(func() {
		mem, err := syscall.Mmap(-1, 0, stackSize, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
		if err != nil {
			stackErr = errors.New("darwin: cannot map a C stack: " + err.Error())
			return
		}
		// A guard at the low end turns an overflow into a fault.
		if err := syscall.Mprotect(mem[:guardSize], syscall.PROT_NONE); err != nil {
			stackErr = errors.New("darwin: cannot guard the C stack: " + err.Error())
			return
		}
		base := uintptr(unsafe.Pointer(&mem[0]))
		stackLo, stackHi = base+guardSize, base+stackSize
	})
	return stackErr
}

// IsMainThread reports whether the caller runs on the process's first thread.
func IsMainThread() bool {
	return plain(mainThreadAddr(), nil)&0xffffffff != 0
}

var plainFrames = sync.Pool{New: func() any { return new(frame) }}

// plain calls fn on the system stack. No callback may run during the call.
func plain(fn uintptr, ints []uintptr) uintptr { return plainCall(fn, ints, nil, nil).r0 }

// plainCall is plain with all the arguments and results of [invokeStack].
func plainCall(fn uintptr, ints []uintptr, flts []float64, mem []uintptr) result {
	if fn == 0 {
		panic(missing())
	}
	f := plainFrames.Get().(*frame)
	*f = frame{fn: fn}
	f.load(ints, flts, mem)
	var p runtime.Pinner
	p.Pin(f)
	syscall3(plainAddr(), uintptr(unsafe.Pointer(f)), 0, 0)
	p.Unpin()
	r := f.result()
	plainFrames.Put(f)
	return r
}

// load fills the argument registers and stack words of a call.
func (f *frame) load(ints []uintptr, flts []float64, mem []uintptr) {
	n := copy(f.ints[:], ints)
	copy(f.stack[:], ints[n:])
	copy(f.stack[:], mem) // only one of the two is ever non-empty
	for i, v := range flts {
		f.flts[i] = math.Float64bits(v)
	}
}

func (f *frame) result() result {
	return result{r0: f.r0, r1: f.r1, f: [4]float64{
		math.Float64frombits(f.f[0]), math.Float64frombits(f.f[1]),
		math.Float64frombits(f.f[2]), math.Float64frombits(f.f[3])}}
}

// result is what a C call returns in registers.
type result struct {
	r0, r1 uintptr
	f      [4]float64
}

// invoke calls the C function fn with integer and floating-point arguments;
// integers beyond the argument registers go on the stack, one 8-byte slot
// each. On the main thread it serves callbacks made during the call.
func invoke(fn uintptr, ints []uintptr, flts []float64) result {
	return invokeStack(fn, ints, flts, nil)
}

// invokeStack is invoke for a call that passes mem on the stack: a structure
// the calling convention does not put in registers.
func invokeStack(fn uintptr, ints []uintptr, flts []float64, mem []uintptr) result {
	if fn == 0 {
		panic(missing())
	}
	overflow := max(len(ints)-regInts, 0)
	if overflow+len(mem) > stackWords || overflow > 0 && len(mem) > 0 || len(flts) > 8 {
		panic("darwin: too many arguments")
	}
	if !IsMainThread() || initStack() != nil {
		// Without the stack switch there are no callbacks.
		return plainCall(fn, ints, flts, mem)
	}
	if depth >= maxDepth {
		panic("darwin: calls nested too deeply")
	}
	if depth == len(frames) {
		f := new(frame)
		pins.Pin(f)
		frames = append(frames, f)
	}
	f := frames[depth]
	*f = frame{fn: fn, sp: stackHi}
	if depth > 0 {
		// Start below the frames of the callback that is being handled.
		f.sp = (frames[depth-1].save - 256) &^ 15
	}
	f.load(ints, flts, mem)
	outer := current
	depth++
	defer func() {
		depth--
		current = outer
	}()
	syscall3(enterAddr(), uintptr(unsafe.Pointer(f)), 0, 0)
	for f.status == 1 {
		serve(f.save)
		syscall3(resumeAddr(), uintptr(unsafe.Pointer(f)), 0, 0)
	}
	return f.result()
}

var (
	dlMu sync.Mutex
	libs = map[string]uintptr{}
	syms = map[string]uintptr{}
)

// open loads a library or framework once.
func open(path string) error {
	dlMu.Lock()
	defer dlMu.Unlock()
	if libs[path] != 0 {
		return nil
	}
	c := append([]byte(path), 0)
	var p runtime.Pinner
	p.Pin(&c[0])
	defer p.Unpin()
	const rtldNow, rtldGlobal = 2, 8
	h := plain(dlopenAddr(), []uintptr{uintptr(unsafe.Pointer(&c[0])), rtldNow | rtldGlobal})
	if h == 0 {
		return errors.New("darwin: cannot load " + path)
	}
	libs[path] = h
	return nil
}

// symbol returns the address of a symbol of the system frameworks or of any
// other loaded library, 0 if absent.
func symbol(name string) uintptr {
	// Before the lookup, which keeps what it finds, absences included.
	_ = Load()
	return lookup(name)
}

// lookup is symbol among the libraries loaded so far.
func lookup(name string) uintptr {
	dlMu.Lock()
	defer dlMu.Unlock()
	if p, ok := syms[name]; ok {
		return p
	}
	c := append([]byte(name), 0)
	var p runtime.Pinner
	p.Pin(&c[0])
	defer p.Unpin()
	rtldDefault := ^uintptr(1) // RTLD_DEFAULT is (void *)-2 in dlfcn.h
	a := plain(dlsymAddr(), []uintptr{rtldDefault, uintptr(unsafe.Pointer(&c[0]))})
	syms[name] = a
	return a
}
