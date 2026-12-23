//go:build windows

package windows

// Every system call of the package is made in this file, and only this file
// turns a pointer to Go memory into the word the system receives. It does so
// while a runtime.Pinner holds the memory, so the collector can neither free
// nor move it before the call returns (https://pkg.go.dev/unsafe#Pointer and
// https://pkg.go.dev/runtime#Pinner). Callers hand over pointers, never
// addresses: safety_test.go fails on any other use of unsafe or of the raw
// call functions.
//
// Memory the system keeps after a call returns is never Go's; see mem.go.

import (
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Every library is loaded from System32, and so is what it imports, whatever
// the program's folder, the current directory or PATH hold
// (https://learn.microsoft.com/windows/win32/api/libloaderapi/nf-libloaderapi-loadlibraryexw).
// kernel32 is in every process already and provides the loading call.
var loadLibraryExW = syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")

const loadLibrarySearchSystem32 = 0x00000800

// library is a system DLL, loaded on first use.
type library struct {
	name   string
	handle atomic.Uintptr
}

func systemLibrary(name string) *library { return &library{name: name} }

// load returns the library's module handle. A failure is not remembered.
func (l *library) load() (uintptr, error) {
	if h := l.handle.Load(); h != 0 {
		return h, nil
	}
	if err := loadLibraryExW.Find(); err != nil {
		return 0, err
	}
	// Two first uses may both load; the loader hands both the same module.
	name := UTF16(l.name)
	h, errno := syscallArgs(loadLibraryExW.Addr(), 0, []arg{elems(name), val(0), val(loadLibrarySearchSystem32)})
	if h == 0 {
		return 0, &LastError{Func: "loading " + l.name, Code: errno}
	}
	l.handle.Store(h)
	return h, nil
}

// lazyProc is an entry point of a library, looked up on first use.
type lazyProc struct {
	lib  *library
	name string
	addr atomic.Uintptr
}

func (p *lazyProc) find() (uintptr, error) {
	if a := p.addr.Load(); a != 0 {
		return a, nil
	}
	h, err := p.lib.load()
	if err != nil {
		return 0, err
	}
	a, err := syscall.GetProcAddress(syscall.Handle(h), p.name)
	if err != nil {
		return 0, err
	}
	p.addr.Store(a)
	return a, nil
}

// Proc is a lazily bound DLL entry point.
type Proc struct{ lazyProc *lazyProc }

func lazy(dll *library, name string) Proc { return Proc{&lazyProc{lib: dll, name: name}} }

// SystemProc is the entry point name of the system library dll, for callers
// outside this package.
func SystemProc(dll, name string) Proc { return lazy(systemLibrary(dll), name) }

// Available reports whether the entry point exists on this system.
func (p Proc) Available() bool {
	_, err := p.lazyProc.find()
	return err == nil
}

// Call invokes the procedure with plain words (handles, integers, addresses
// of system memory) and returns r1 and the last-error value. A call that
// passes Go memory goes through invoke.
func (p Proc) Call(args ...uintptr) (uintptr, syscall.Errno) {
	addr, err := p.lazyProc.find()
	if err != nil {
		return 0, syscall.ERROR_PROC_NOT_FOUND
	}
	r, _, e := syscall.SyscallN(addr, args...)
	return r, e
}

// arg is one argument of a call: a word, or Go memory the call holds. Make one
// with val, ref or elems.
type arg struct {
	word uintptr
	mem  unsafe.Pointer
	// elem is set when the memory itself holds pointers: n values of that type
	// start at mem, and what they point at is held too.
	elem reflect.Type
	n    int
}

// val passes a word.
func val(w uintptr) arg { return arg{word: w} }

// ref passes the address of *p, or NULL.
func ref[T any](p *T) arg {
	if p == nil {
		return arg{}
	}
	return arg{mem: unsafe.Pointer(p), elem: withPointers(reflect.TypeFor[T]()), n: 1}
}

// elems passes the address of the first element of s, or NULL when s is empty.
func elems[T any](s []T) arg {
	if len(s) == 0 {
		return arg{}
	}
	return arg{mem: unsafe.Pointer(&s[0]), elem: withPointers(reflect.TypeFor[T]()), n: len(s)}
}

// maxArgs is above the most parameters of any function called (CreateWindowExW has 12).
const maxArgs = 16

// invoke calls the procedure, holding all Go memory among args until it
// returns.
func (p Proc) invoke(args ...arg) (uintptr, syscall.Errno) {
	addr, err := p.lazyProc.find()
	if err != nil {
		return 0, syscall.ERROR_PROC_NOT_FOUND
	}
	return syscallArgs(addr, 0, args)
}

// syscallArgs calls fn. A non-zero first is passed before args.
func syscallArgs(fn, first uintptr, args []arg) (uintptr, syscall.Errno) {
	var pin runtime.Pinner
	defer pin.Unpin()
	var words [maxArgs]uintptr
	n := 0
	if first != 0 {
		words[0], n = first, 1
	}
	for _, a := range args {
		if a.mem == nil {
			words[n] = a.word
		} else {
			hold(&pin, a.mem, a.elem, a.n, 0)
			words[n] = uintptr(a.mem) // pinned by hold
		}
		n++
	}
	r, _, e := syscall.SyscallN(fn, words[:n]...)
	return r, e
}

// maxDepth bounds the chain of pointers followed from an argument.
const maxDepth = 4

// hold pins the memory at p and everything it points at. Pinning memory that
// is not Go's does nothing, so fields holding system pointers are harmless.
func hold(pin *runtime.Pinner, p unsafe.Pointer, elem reflect.Type, n, depth int) {
	if depth > maxDepth {
		panic("windows: argument nests too deeply")
	}
	pin.Pin(p)
	if elem == nil {
		return
	}
	for i := range n {
		follow(pin, unsafe.Add(p, uintptr(i)*elem.Size()), elem, depth)
	}
}

// follow holds what the value of type t at p points at.
func follow(pin *runtime.Pinner, p unsafe.Pointer, t reflect.Type, depth int) {
	switch t.Kind() {
	case reflect.Pointer:
		if to := *(*unsafe.Pointer)(p); to != nil {
			hold(pin, to, withPointers(t.Elem()), 1, depth+1)
		}
	case reflect.UnsafePointer:
		if to := *(*unsafe.Pointer)(p); to != nil {
			pin.Pin(to)
		}
	case reflect.Array:
		if e := withPointers(t.Elem()); e != nil {
			for i := range t.Len() {
				follow(pin, unsafe.Add(p, uintptr(i)*e.Size()), e, depth)
			}
		}
	case reflect.Struct:
		for i := range t.NumField() {
			if f := t.Field(i); withPointers(f.Type) != nil {
				follow(pin, unsafe.Add(p, f.Offset), f.Type, depth)
			}
		}
	}
}

// pointerTypes caches, for arrays and structs, whether they hold pointers.
var pointerTypes sync.Map // reflect.Type -> bool

// withPointers returns t if a value of it holds pointers and nil if it does
// not. It panics for a type with no C layout (a string, slice, map, channel,
// function or interface): passing one is a mistake in this package.
func withPointers(t reflect.Type) reflect.Type {
	switch k := t.Kind(); {
	case k >= reflect.Bool && k <= reflect.Complex128:
		return nil
	case k == reflect.Pointer || k == reflect.UnsafePointer:
		return t
	case k == reflect.Array || k == reflect.Struct:
		has, ok := pointerTypes.Load(t)
		if !ok {
			found := false
			if k == reflect.Array {
				found = withPointers(t.Elem()) != nil
			} else {
				for i := range t.NumField() {
					found = withPointers(t.Field(i).Type) != nil || found
				}
			}
			has, _ = pointerTypes.LoadOrStore(t, found)
		}
		if has.(bool) {
			return t
		}
		return nil
	}
	panic("windows: " + t.String() + " cannot be passed to the system")
}

// mustBeFlat panics if a T holds pointers: such a value must not be written to
// system memory, where the collector would not see them.
func mustBeFlat[T any]() {
	if withPointers(reflect.TypeFor[T]()) != nil {
		panic("windows: a Go pointer cannot be stored in system memory")
	}
}

// maxVtableIndex bounds a method index, so a wrong index cannot read far past a table.
const maxVtableIndex = 512

// VtblCall calls method index of the COM object obj (a pointer to a pointer to
// its method table), passing obj as the first argument
// (https://learn.microsoft.com/windows/win32/com/com-objects-and-interfaces).
// The table is system or provider memory, never Go's. args are plain words.
func VtblCall(obj uintptr, index int, args ...uintptr) HRESULT {
	fn := method(obj, index)
	if fn == 0 {
		return ePointer
	}
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return HRESULT(int32(r))
}

// vtblInvoke is VtblCall for a method that is passed Go memory.
func vtblInvoke(obj uintptr, index int, args ...arg) HRESULT {
	fn := method(obj, index)
	if fn == 0 {
		return ePointer
	}
	r, _ := syscallArgs(fn, obj, args)
	return HRESULT(int32(r))
}

const ePointer = HRESULT(-2147467261) // E_POINTER

// method reads an entry of obj's method table, 0 when obj or index is invalid.
func method(obj uintptr, index int) uintptr {
	if obj == 0 || index < 0 || index >= maxVtableIndex {
		return 0
	}
	return Load[uintptr](Load[uintptr](obj) + uintptr(index)*unsafe.Sizeof(obj))
}
