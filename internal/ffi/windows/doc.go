//go:build windows

// Package windows is the thin, confined call layer over the Win32 API. It is
// the only place of oneplatform that uses package unsafe on Windows.
//
// Rules the package keeps:
//   - Every DLL entry point is a lazily bound procedure called through
//     syscall.SyscallN; a missing optional entry point is reported as an
//     error value by [Proc.Available], never a panic.
//   - A pointer to Go memory is converted to uintptr inside the argument list
//     of the call, so it stays valid for the call's duration. Memory the
//     system keeps after a call returns (a window class name, a clipboard
//     block) is allocated by the system.
//   - Sizes and counts are validated before they reach the system.
//   - Strings are UTF-16 without allocation beyond the conversion.
//
// Callers above this package never import unsafe. Each wrapper cites the
// documentation page of the function it calls.
package windows
