//go:build darwin && !ios

package darwin

import (
	"errors"
	"math"
	"runtime"
	"unsafe"
)

// The System V x86-64 ABI, which macOS follows: six integer and eight
// floating-point argument registers. A structure larger than 16 bytes
// (NSRect) is passed on the stack and returned through a pointer the caller
// gives in the first integer register; such a method is sent with
// objc_msgSend_stret (Objective-C runtime reference).
const (
	regInts    = 6
	stackWords = 8
)

// frame is the argument block shared with the assembly in call_amd64.s.
type frame struct {
	fn     uintptr
	sp     uintptr // top of the C stack for this call
	status uintptr // 0 returned, 1 a callback is waiting
	save   uintptr // register save area of the waiting callback
	r0, r1 uintptr
	f      [4]uint64 // the first two are XMM0 and XMM1
	ints   [regInts]uintptr
	flts   [8]uint64
	stack  [stackWords]uintptr
	// Registers of the Go side, restored when control returns to Go.
	host [7]uintptr
}

var fnMsgSendStret uintptr

func loadArch() error {
	if fnMsgSendStret = lookup("objc_msgSend_stret"); fnMsgSendStret == 0 {
		return errors.New("darwin: missing symbol objc_msgSend_stret")
	}
	return nil
}

func rectWords(r Rect) []uintptr {
	return []uintptr{uintptr(math.Float64bits(r.X)), uintptr(math.Float64bits(r.Y)),
		uintptr(math.Float64bits(r.W)), uintptr(math.Float64bits(r.H))}
}

// SendRect sends a method whose first parameter is an NSRect; args follow it.
func SendRect(obj ID, sel string, r Rect, args ...uintptr) uintptr {
	if obj == 0 {
		return 0
	}
	return invokeStack(fnMsgSend, message(obj, sel, args), nil, rectWords(r)).r0
}

func rectResult(obj ID, sel string, first *Rect, args []uintptr) Rect {
	if obj == 0 {
		return Rect{}
	}
	var mem []uintptr
	if first != nil {
		mem = rectWords(*first)
	}
	out := new(Rect)
	var p runtime.Pinner
	p.Pin(out)
	defer p.Unpin()
	ints := append([]uintptr{uintptr(unsafe.Pointer(out))}, message(obj, sel, args)...)
	invokeStack(fnMsgSendStret, ints, nil, mem)
	return *out
}

// FuncRect is [Func] for a C function whose last parameter is a CGRect.
func FuncRect(name string, args []uintptr, r Rect) uintptr {
	fn := symbol(name)
	if fn == 0 {
		return 0
	}
	return invokeStack(fn, args, nil, rectWords(r)).r0
}

// FuncGetRect calls a C function that returns a CGRect.
func FuncGetRect(name string, args []uintptr) Rect {
	fn := symbol(name)
	if fn == 0 {
		return Rect{}
	}
	out := new(Rect)
	var p runtime.Pinner
	p.Pin(out)
	defer p.Unpin()
	invoke(fn, append([]uintptr{uintptr(unsafe.Pointer(out))}, args...), nil)
	return *out
}

// imageCreateArgs are the arguments of CGImageCreate for 8-bit components and
// 32-bit pixels, without a decode array or interpolation and with the default
// intent. The last five are on the stack, one slot each.
func imageCreateArgs(width, height, stride, space, info, provider uintptr) []uintptr {
	return []uintptr{width, height, 8, 32, stride, space, info, provider, 0, 0, 0}
}

// saved is what the callback entry writes on the C stack, followed by what the
// caller left there.
type saved struct {
	regs   [6]uintptr // RDI, RSI, RDX, RCX, R8, R9
	xmm    [8]uint64
	callee [6]uintptr // RBX, RBP, R12 to R15
	stret  uintptr    // the method returns through the pointer in RDI
	ret    uintptr    // return address
	stack  [4]uintptr // arguments passed on the stack
}

// first is the register of the receiver.
func (s *saved) first() int {
	if s.stret != 0 {
		return 1
	}
	return 0
}

func (s *saved) receiver() (self, sel uintptr) { return s.regs[s.first()], s.regs[s.first()+1] }

// answer loads the result registers the callback returns with. It leaves the
// rest of the save area as it was.
func (s *saved) answer(r *returned) {
	if s.stret != 0 {
		*(*Rect)(foreign(s.regs[0])) = r.rect
		// The pointer is also the result, in RAX (regs[0]).
		return
	}
	s.regs[0], s.regs[1] = r.r0, r.r1
	// An NSPoint comes back in XMM0 and XMM1; its handler sets it as the
	// origin of rect, which is zero for every other result.
	s.xmm[0], s.xmm[1] = math.Float64bits(r.rect.X), math.Float64bits(r.rect.Y)
}

// arg is the i-th integer argument of a callback, from the registers and then
// the stack.
func (s *saved) arg(i int) uintptr {
	if i < len(s.regs) {
		return s.regs[i]
	}
	return s.stack[i-len(s.regs)]
}

// Int returns the i-th integer or object parameter after self and _cmd;
// i is 0 to 5.
func (c *Call) Int(i int) uintptr {
	n := c.args.first() + 2 + i
	if n < len(c.args.regs) {
		return c.args.regs[n]
	}
	return c.args.stack[n-len(c.args.regs)]
}

// Float returns the i-th floating-point parameter; i is 0 to 7.
func (c *Call) Float(i int) float64 { return math.Float64frombits(c.args.xmm[i]) }

// Rect returns a method's first parameter, an NSRect.
func (c *Call) Rect() Rect {
	s := &c.args.stack
	f := func(i int) float64 { return math.Float64frombits(uint64(s[i])) }
	return Rect{f(0), f(1), f(2), f(3)}
}

// RangeArg returns an NSRange parameter whose first word is the i-th integer
// parameter. A structure that does not fit the registers left goes to the
// stack whole; these methods have no other parameter there before it.
func (c *Call) RangeArg(i int) Range {
	if c.args.first()+2+i+1 < len(c.args.regs) {
		return Range{c.Int(i), c.Int(i + 1)}
	}
	return Range{c.args.stack[0], c.args.stack[1]}
}
