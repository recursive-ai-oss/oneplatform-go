// Package ios connects a Go program to UIKit, without cgo.
//
// The program is built with the ordinary Go linker for macOS with -tags ios,
// which selects the standard library's iOS code, and the build tool then marks
// the image for the iOS Simulator. UIKit calls the methods of the classes this
// package registers on the main thread; they are assembly that hands each call
// to Go through a pipe and performs the C calls Go asks for, so no Go code runs
// inside a UIKit callback. Package mobile describes the conversation.
//
// The assembly here reads and writes memory at addresses the platform hands
// out, and calls C functions by address. It is the only place that does, and
// the one use of package unsafe is the linkname that reaches syscall.syscall,
// the runtime's way of calling a C function from a goroutine.
package ios
