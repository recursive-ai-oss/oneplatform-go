//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"unsafe"
)

// ID is an Objective-C object pointer; 0 is nil.
type ID = uintptr

// Rect is an NSRect or CGRect in points.
type Rect struct{ X, Y, W, H float64 }

// Point is an NSPoint.
type Point struct{ X, Y float64 }

// Size is an NSSize.
type Size struct{ W, H float64 }

// Range is an NSRange; offsets into strings count UTF-16 code units.
type Range struct{ Location, Length uintptr }

// NotFound is NSNotFound (NSObjCRuntime.h: NSIntegerMax).
const NotFound = uintptr(math.MaxInt64)

var (
	loadErr error

	fnMsgSend, fnSelRegister, fnGetClass, fnGetProtocol, fnAllocPair, fnRegisterPair, fnAddMethod,
	fnAddProtocol, fnObjectClass, fnSuperclass, fnPoolPush, fnPoolPop, fnRetain, fnRelease,
	fnMethodImp, fnResponds uintptr

	selMu sync.Mutex
	sels  = map[string]uintptr{}
	clss  = map[string]uintptr{}
)

// Loading is in two steps. The Objective-C runtime, whose functions the
// package keeps the addresses of, is opened while the program initialises, so
// that no function can jump to an address that is still unset. The system
// frameworks are costly, and a program that only imports a package built on
// this one should not pay for them: they are opened by the first class lookup
// or symbol lookup, which is where every use of them begins.
func init() { loadErr = loadRuntime() }

// frameworks opens the system frameworks, once.
var frameworks = sync.OnceValue(func() error {
	for _, p := range []string{
		"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
		"/System/Library/Frameworks/Foundation.framework/Foundation",
		"/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics",
		"/System/Library/Frameworks/QuartzCore.framework/QuartzCore",
		"/System/Library/Frameworks/AppKit.framework/AppKit",
		"/System/Library/Frameworks/UniformTypeIdentifiers.framework/UniformTypeIdentifiers",
	} {
		if err := open(p); err != nil {
			return err
		}
	}
	return nil
})

// Load opens the frameworks the package calls, if nothing has yet, and reports
// whether they and the Objective-C runtime are there. It returns the first
// failure every time. Calling it first is optional: [Class], [Symbol] and the
// C function calls load what they need. If the runtime itself could not be
// opened, calling into it panics with that error's text.
func Load() error {
	if loadErr != nil {
		return loadErr
	}
	return frameworks()
}

// missing is what a call of an unset address panics with.
func missing() string {
	if loadErr != nil {
		return "darwin: call of a function that is not loaded: " + loadErr.Error()
	}
	return "darwin: call of a function that is not there"
}

func loadRuntime() error {
	if err := open("/usr/lib/libobjc.A.dylib"); err != nil {
		return err
	}
	for name, dst := range map[string]*uintptr{
		"objc_msgSend": &fnMsgSend, "sel_registerName": &fnSelRegister, "objc_getClass": &fnGetClass,
		"objc_getProtocol": &fnGetProtocol, "objc_allocateClassPair": &fnAllocPair, "objc_registerClassPair": &fnRegisterPair,
		"class_addMethod": &fnAddMethod, "class_addProtocol": &fnAddProtocol, "object_getClass": &fnObjectClass,
		"class_getSuperclass": &fnSuperclass, "objc_autoreleasePoolPush": &fnPoolPush, "objc_autoreleasePoolPop": &fnPoolPop,
		"objc_retain": &fnRetain, "objc_release": &fnRelease,
		"class_getMethodImplementation": &fnMethodImp, "class_respondsToSelector": &fnResponds,
	} {
		if *dst = lookup(name); *dst == 0 {
			return errors.New("darwin: missing symbol " + name)
		}
	}
	if err := loadArch(); err != nil {
		return err
	}
	return initStack()
}

// named calls a C function that takes one C string.
func named(fn uintptr, s string) uintptr {
	b := append([]byte(s), 0)
	var p runtime.Pinner
	p.Pin(&b[0])
	defer p.Unpin()
	return plain(fn, []uintptr{uintptr(unsafe.Pointer(&b[0]))})
}

// Sel returns the selector with the given name.
func Sel(name string) uintptr {
	selMu.Lock()
	defer selMu.Unlock()
	s, ok := sels[name]
	if !ok {
		s = named(fnSelRegister, name)
		sels[name] = s
	}
	return s
}

// Class returns the class with the given name, 0 if there is none.
func Class(name string) ID {
	// A class is only there once its framework is; see init.
	_ = Load()
	selMu.Lock()
	defer selMu.Unlock()
	c, ok := clss[name]
	if !ok {
		c = named(fnGetClass, name)
		if c != 0 {
			clss[name] = c
		}
	}
	return c
}

// message builds the integer arguments of a message: receiver, selector, args.
func message(obj ID, sel string, args []uintptr) []uintptr {
	return append([]uintptr{obj, Sel(sel)}, args...)
}

func send(obj ID, sel string, ints []uintptr, flts []float64) result {
	if obj == 0 {
		return result{} // a message to nil answers zero
	}
	return invoke(fnMsgSend, message(obj, sel, ints), flts)
}

// Send sends a message with integer and object arguments and returns the
// integer result. A nil receiver answers 0.
func Send(obj ID, sel string, args ...uintptr) uintptr { return send(obj, sel, args, nil).r0 }

// SendF is Send for a method with floating-point parameters (CGFloat, and the
// members of NSPoint and NSSize in order); integer parameters keep their own
// order. A method taking an NSRect needs [SendRect].
func SendF(obj ID, sel string, args []uintptr, floats ...float64) uintptr {
	return send(obj, sel, args, floats).r0
}

// SendSuper runs, on obj, the method that instances of class have for sel:
// what a method of a subclass calls for the behaviour it inherits. The method
// takes and returns integers and objects only. A class without it answers 0.
// Main thread only when the method is one of ours.
func SendSuper(obj ID, class, sel string, args ...uintptr) uintptr {
	c := Class(class)
	if obj == 0 || c == 0 || plain(fnResponds, []uintptr{c, Sel(sel)})&0xff == 0 {
		return 0
	}
	imp := plain(fnMethodImp, []uintptr{c, Sel(sel)})
	return invoke(imp, message(obj, sel, args), nil).r0
}

// Bool is the BOOL result of Send; only the low byte is defined.
func Bool(obj ID, sel string, args ...uintptr) bool { return Send(obj, sel, args...)&0xff != 0 }

// Float returns a CGFloat or double result.
func Float(obj ID, sel string, args ...uintptr) float64 { return send(obj, sel, args, nil).f[0] }

// GetRect returns an NSRect result.
func GetRect(obj ID, sel string, args ...uintptr) Rect { return rectResult(obj, sel, nil, args) }

// RectRect sends a method that takes an NSRect first and returns an NSRect.
func RectRect(obj ID, sel string, r Rect, args ...uintptr) Rect {
	return rectResult(obj, sel, &r, args)
}

// GetPoint returns an NSPoint or NSSize result.
func GetPoint(obj ID, sel string, args ...uintptr) Point {
	f := send(obj, sel, args, nil).f
	return Point{f[0], f[1]}
}

// PointPoint sends a method that takes an NSPoint first and returns one.
func PointPoint(obj ID, sel string, p Point, args ...uintptr) Point {
	f := send(obj, sel, args, []float64{p.X, p.Y}).f
	return Point{f[0], f[1]}
}

// GetRange returns an NSRange result.
func GetRange(obj ID, sel string, args ...uintptr) Range {
	r := send(obj, sel, args, nil)
	return Range{r.r0, r.r1}
}

// Retain and Release adjust an object's reference count.
func Retain(obj ID) ID {
	if obj == 0 {
		return 0
	}
	return plain(fnRetain, []uintptr{obj})
}

// Release gives up one reference.
func Release(obj ID) {
	if obj != 0 {
		invoke(fnRelease, []uintptr{obj}, nil)
	}
}

// New returns [[class alloc] init], owned by the caller.
func New(class string) ID { return Send(Send(Class(class), "alloc"), "init") }

// Pool runs fn inside an autorelease pool, so temporaries die with it. The
// goroutine stays on its thread for the duration.
func Pool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	p := plain(fnPoolPush, nil)
	defer invoke(fnPoolPop, []uintptr{p}, nil)
	fn()
}

const utf8Encoding = 4 // NSUTF8StringEncoding

// String returns an autoreleased NSString holding a copy of s. Bytes that are
// not UTF-8 are replaced, so the result is never nil.
func String(s string) ID {
	s = validUTF8(s)
	b := append([]byte(s), 0)
	var p runtime.Pinner
	p.Pin(&b[0])
	defer p.Unpin()
	obj := Send(Class("NSString"), "alloc")
	obj = Send(obj, "initWithBytes:length:encoding:", uintptr(unsafe.Pointer(&b[0])), uintptr(len(s)), utf8Encoding)
	return Send(obj, "autorelease")
}

// ErrTooLarge reports data beyond the caller's limit.
var ErrTooLarge = errors.New("darwin: data larger than the limit")

// GoString copies an NSString of at most limit UTF-8 bytes.
func GoString(s ID, limit int) (string, error) {
	if s == 0 {
		return "", nil
	}
	n := Send(s, "lengthOfBytesUsingEncoding:", utf8Encoding)
	if n == 0 {
		return "", nil
	}
	if limit < 0 || n > uintptr(limit) {
		return "", ErrTooLarge
	}
	return string(copyMemory(Send(s, "UTF8String"), int(n))), nil
}

// copyMemory copies n bytes of foreign memory at p; n has been checked.
func copyMemory(p uintptr, n int) []byte {
	if p == 0 || n <= 0 {
		return nil
	}
	out := make([]byte, n)
	copy(out, unsafe.Slice((*byte)(foreign(p)), n))
	return out
}

// foreign converts the address of memory Go does not manage to a pointer.
func foreign(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

// Data returns an autoreleased NSData holding a copy of b.
func Data(b []byte) ID {
	if len(b) == 0 {
		return Send(Class("NSData"), "data")
	}
	var p runtime.Pinner
	p.Pin(&b[0])
	defer p.Unpin()
	return Send(Class("NSData"), "dataWithBytes:length:", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
}

// GoBytes copies an NSData of at most limit bytes.
func GoBytes(data ID, limit int) ([]byte, error) {
	if data == 0 {
		return nil, nil
	}
	n := Send(data, "length")
	if limit < 0 || n > uintptr(limit) {
		return nil, ErrTooLarge
	}
	return copyMemory(Send(data, "bytes"), int(n)), nil
}

// Array returns an autoreleased NSArray of the objects, at most 1<<16.
func Array(objs ...ID) ID {
	if len(objs) == 0 {
		return Send(Class("NSArray"), "array")
	}
	if len(objs) > 1<<16 {
		objs = objs[:1<<16]
	}
	var p runtime.Pinner
	p.Pin(&objs[0])
	defer p.Unpin()
	return Send(Class("NSArray"), "arrayWithObjects:count:", uintptr(unsafe.Pointer(&objs[0])), uintptr(len(objs)))
}

// Constant returns the object held by an exported NSString * (or other object
// pointer) variable of a framework, 0 if the symbol is missing.
func Constant(name string) ID {
	p := symbol(name)
	if p == 0 {
		return 0
	}
	return *(*uintptr)(foreign(p))
}

// Method is one method of a class made by NewClass.
type Method struct {
	// Sel is the selector and Types its Objective-C type encoding.
	Sel, Types string
	// Do handles a call, on the main thread.
	Do func(*Call)
}

// Call is one invocation of a method added by NewClass. The result is zero
// unless one of the Return methods sets it.
type Call struct {
	Self ID
	args saved // parameters as received
	ret  returned
}

// returned is what a handler answers.
type returned struct {
	r0, r1 uintptr
	rect   Rect
}

// Return sets the integer or object result.
func (c *Call) Return(v uintptr) { c.ret.r0 = v }

// ReturnBool sets a BOOL result.
func (c *Call) ReturnBool(v bool) {
	c.ret.r0 = 0
	if v {
		c.ret.r0 = 1
	}
}

// ReturnRange sets an NSRange result.
func (c *Call) ReturnRange(r Range) { c.ret.r0, c.ret.r1 = r.Location, r.Length }

// ReturnPoint sets an NSPoint or NSSize result.
func (c *Call) ReturnPoint(p Point) { c.ret.rect = Rect{X: p.X, Y: p.Y} }

// ReturnRect sets an NSRect result.
func (c *Call) ReturnRect(r Rect) { c.ret.rect = r }

// PutRange writes r through an NSRangePointer parameter; 0 is ignored.
func PutRange(p uintptr, r Range) {
	if p != 0 {
		*(*Range)(foreign(p)) = r
	}
}

type methodKey struct{ class, sel uintptr }

var (
	methodMu sync.Mutex
	methods  = map[methodKey]func(*Call){}
)

// NewClass registers a subclass of super that conforms to the protocols and
// implements the methods. A class is registered once per process.
func NewClass(name, super string, protocols []string, ms []Method) (ID, error) {
	if c := Class(name); c != 0 {
		return c, nil
	}
	sc := Class(super)
	if sc == 0 {
		return 0, fmt.Errorf("darwin: no class %s", super)
	}
	b := append([]byte(name), 0)
	var p runtime.Pinner
	p.Pin(&b[0])
	defer p.Unpin()
	cls := plain(fnAllocPair, []uintptr{sc, uintptr(unsafe.Pointer(&b[0])), 0})
	if cls == 0 {
		return 0, fmt.Errorf("darwin: cannot create class %s", name)
	}
	for _, pn := range protocols {
		if proto := named(fnGetProtocol, pn); proto != 0 {
			plain(fnAddProtocol, []uintptr{cls, proto})
		}
	}
	for _, m := range ms {
		imp := callbackAddr()
		// A result too large for registers is written through a pointer.
		if strings.HasPrefix(m.Types, "{CGRect=") {
			imp = callbackStretAddr()
		}
		types := append([]byte(m.Types), 0)
		var tp runtime.Pinner
		tp.Pin(&types[0])
		sel := Sel(m.Sel)
		ok := plain(fnAddMethod, []uintptr{cls, sel, imp, uintptr(unsafe.Pointer(&types[0]))})
		tp.Unpin()
		if ok&0xff == 0 {
			return 0, fmt.Errorf("darwin: cannot add %s to %s", m.Sel, name)
		}
		methodMu.Lock()
		methods[methodKey{cls, sel}] = m.Do
		methodMu.Unlock()
	}
	plain(fnRegisterPair, []uintptr{cls})
	return cls, nil
}

// serve runs the handler of the callback whose registers are saved at save.
func serve(save uintptr) {
	s := (*saved)(foreign(save))
	if serveExtern(s) {
		return
	}
	self, sel := s.receiver()
	c := &Call{Self: self, args: *s}
	var fn func(*Call)
	methodMu.Lock()
	// The object's class may be a subclass of ours (key-value observing makes one).
	for cls := plain(fnObjectClass, []uintptr{c.Self}); cls != 0 && fn == nil; cls = plain(fnSuperclass, []uintptr{cls}) {
		fn = methods[methodKey{cls, sel}]
	}
	methodMu.Unlock()
	if fn != nil {
		fn(c)
	}
	// Written last: calls the handler made ran below this area.
	s.answer(&c.ret)
}
