//go:build windows

package windows

import (
	"errors"
	"syscall"
	"unicode/utf16"
)

// ErrNotFound is returned when an entry point is missing.
var ErrNotFound = errors.New("windows: entry point not available")

var (
	user32   = systemLibrary("user32.dll")
	gdi32    = systemLibrary("gdi32.dll")
	kernel32 = systemLibrary("kernel32.dll")
	imm32    = systemLibrary("imm32.dll")
	dwmapi   = systemLibrary("dwmapi.dll")
	ole32    = systemLibrary("ole32.dll")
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
