//go:build windows

// Package windows is the thin, confined call layer over the Win32 API. It is
// the only place of oneplatform that uses package unsafe on Windows.
//
// Rules the package keeps:
//   - Every DLL entry point is a lazily bound procedure called through
//     syscall.SyscallN; a missing optional entry point is reported as an
//     error value by [Proc.Available], never a panic.
//   - A call that passes Go memory takes the pointer itself and pins it, and
//     what it points at, until the system returns (call.go). No other code
//     makes an address out of a Go pointer, which safety_test.go enforces.
//     Memory the system keeps after a call returns (a clipboard block, a COM
//     object, a method table) is allocated by the system.
//   - Sizes and counts are validated before they reach the system.
//   - Strings are UTF-16 without allocation beyond the conversion.
//
// Callers above this package never import unsafe. Each wrapper cites the
// documentation page of the function it calls.
package windows
