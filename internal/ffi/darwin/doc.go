// Package darwin calls libobjc, Foundation, AppKit, QuartzCore and
// CoreGraphics from pure Go, without cgo, on macOS, on arm64 and amd64. It is the only
// package of the module that uses unsafe on macOS.
//
// # Mechanism
//
// libSystem, which every Go program on macOS already links, supplies dlopen
// and dlsym through dynamic imports. A C function is called by handing an
// assembly trampoline a frame of register values; the trampoline follows the
// AArch64 procedure call standard as Apple documents it, or the System V
// x86-64 ABI.
//
// Go has no supported way for C to call a Go function without cgo, but AppKit
// needs one: delegates, views and text input are called back synchronously,
// often while a call of ours is still in progress. So calls that may call back
// run on a second stack owned by this package. When AppKit calls one of our
// methods, the assembly entry point saves the C registers on that stack and
// returns to the Go code that made the outermost call, which runs the handler
// as ordinary Go and then resumes the C frames where they stopped. Nested calls
// made by a handler start below the suspended frames, so the stack unwinds in
// order. No part of the Go runtime is involved.
//
// # Threads
//
// AppKit belongs to the process's first thread. [Send] and the other message
// functions run callbacks only there; from any other thread they make a plain
// call in which our methods answer zero. Handlers therefore run on the main
// thread.
//
// # Pointers
//
// Go memory handed to C is pinned for the duration of the call, or lives in a
// frame pinned for the life of the process. Every length is checked before it
// is used.
package darwin
