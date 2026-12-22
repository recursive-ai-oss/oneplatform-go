//go:build darwin && !ios

package darwin

import "math"

// The Procedure Call Standard for the Arm 64-bit Architecture, with Apple's
// changes: eight integer and eight floating-point argument registers, and a
// structure of up to four doubles (NSRect) travels in floating-point ones.
const (
	regInts    = 8
	stackWords = 4
)

// frame is the argument block shared with the assembly in call_arm64.s.
type frame struct {
	fn     uintptr
	sp     uintptr // top of the C stack for this call
	status uintptr // 0 returned, 1 a callback is waiting
	save   uintptr // register save area of the waiting callback
	r0, r1 uintptr
	f      [4]uint64
	ints   [regInts]uintptr
	flts   [8]uint64
	stack  [stackWords]uintptr
	// Registers of the Go side, restored when control returns to Go.
	host [21]uintptr
}

func loadArch() error { return nil }

// FuncRect is [Func] for a C function whose last parameter is a CGRect.
func FuncRect(name string, args []uintptr, r Rect) uintptr {
	return Func(name, args, r.X, r.Y, r.W, r.H)
}

// FuncGetRect calls a C function that returns a CGRect.
func FuncGetRect(name string, args []uintptr) Rect {
	fn := symbol(name)
	if fn == 0 {
		return Rect{}
	}
	f := invoke(fn, args, nil).f
	return Rect{f[0], f[1], f[2], f[3]}
}

func rectWords(r Rect) []float64 { return []float64{r.X, r.Y, r.W, r.H} }

// SendRect sends a method whose first parameter is an NSRect; args follow it.
func SendRect(obj ID, sel string, r Rect, args ...uintptr) uintptr {
	return send(obj, sel, args, rectWords(r)).r0
}

func rectResult(obj ID, sel string, first *Rect, args []uintptr) Rect {
	var flts []float64
	if first != nil {
		flts = rectWords(*first)
	}
	f := send(obj, sel, args, flts).f
	return Rect{f[0], f[1], f[2], f[3]}
}

// imageCreateArgs are the arguments of CGImageCreate for 8-bit components and
// 32-bit pixels, without a decode array or interpolation and with the default
// intent. The last three are on the stack, which Apple's convention packs by
// size: the bool and the int32 rendering intent share a slot.
func imageCreateArgs(width, height, stride, space, info, provider uintptr) []uintptr {
	return []uintptr{width, height, 8, 32, stride, space, info, provider, 0, 0}
}

// saved is the register save area the callback entry writes on the C stack.
type saved struct {
	x  [8]uintptr
	x8 uintptr
	d  [8]uint64
}

func (s *saved) receiver() (self, sel uintptr) { return s.x[0], s.x[1] }

// answer loads the result registers the callback returns with.
func (s *saved) answer(r *returned) {
	s.x = [8]uintptr{r.r0, r.r1}
	s.d = [8]uint64{math.Float64bits(r.rect.X), math.Float64bits(r.rect.Y),
		math.Float64bits(r.rect.W), math.Float64bits(r.rect.H)}
}

// arg is the i-th integer argument register of a callback.
func (s *saved) arg(i int) uintptr { return s.x[i] }

// Int returns the i-th integer or object parameter after self and _cmd;
// i is 0 to 5.
func (c *Call) Int(i int) uintptr { return c.args.x[2+i] }

// Float returns the i-th floating-point parameter; i is 0 to 7.
func (c *Call) Float(i int) float64 { return math.Float64frombits(c.args.d[i]) }

// Rect returns a method's first parameter, an NSRect.
func (c *Call) Rect() Rect { return Rect{c.Float(0), c.Float(1), c.Float(2), c.Float(3)} }

// RangeArg returns an NSRange parameter whose first word is the i-th integer
// parameter.
func (c *Call) RangeArg(i int) Range { return Range{c.Int(i), c.Int(i + 1)} }
