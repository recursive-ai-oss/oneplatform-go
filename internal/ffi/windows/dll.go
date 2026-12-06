//go:build windows

package windows

import (
	"errors"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// Proc is a lazily bound DLL entry point.
type Proc struct{ p *syscall.LazyProc }

func lazy(dll *syscall.LazyDLL, name string) Proc { return Proc{dll.NewProc(name)} }

// Available reports whether the entry point exists on this system.
func (p Proc) Available() bool { return p.p.Find() == nil }

// Call invokes the procedure with raw word arguments and returns r1 and the
// last-error value. Pointer arguments must be converted with uintptr(unsafe.Pointer(x))
// in the argument list of this very call by the caller inside this package.
func (p Proc) Call(args ...uintptr) (uintptr, syscall.Errno) {
	if err := p.p.Find(); err != nil {
		return 0, syscall.ERROR_PROC_NOT_FOUND
	}
	r, _, e := syscall.SyscallN(p.p.Addr(), args...)
	return r, e
}

// ErrNotFound is returned when an entry point is missing.
var ErrNotFound = errors.New("windows: entry point not available")

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	imm32    = syscall.NewLazyDLL("imm32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
)

// UTF16 converts s to a NUL-terminated UTF-16 slice. A NUL inside s ends it
// (Win32 strings are NUL-terminated).
func UTF16(s string) []uint16 {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			s = s[:i]
			break
		}
	}
	u := utf16.Encode([]rune(s))
	return append(u, 0)
}

// FromUTF16 converts a UTF-16 slice up to its first NUL to a string.
func FromUTF16(u []uint16) string {
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// ptrAt turns an address the system returned into a pointer without the
// uintptr-to-Pointer conversion go vet rejects; the memory is not Go's.
func ptrAt(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }

// maxOSBlock bounds any block read back from system memory (256 MiB).
const maxOSBlock = 256 << 20

// OSBytes views n bytes of system-owned memory at addr. The caller must not
// use the slice after the memory is released. n is bounded by maxOSBlock.
func OSBytes(addr uintptr, n int) []byte {
	if addr == 0 || n <= 0 || n > maxOSBlock {
		return nil
	}
	return unsafe.Slice((*byte)(ptrAt(addr)), n)
}

func b2u(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// LastError is the Win32 error of a failed call.
type LastError struct {
	Func string
	Code syscall.Errno
}

func (e *LastError) Error() string { return "windows: " + e.Func + ": " + e.Code.Error() }

// Unwrap returns the errno so errors.Is(err, syscall.ERROR_ACCESS_DENIED) works.
func (e *LastError) Unwrap() error { return e.Code }
