// Package android starts the Go runtime inside an Android app's process and
// connects it to the activity's main thread, without cgo.
//
// The program is built with the ordinary Go linker as a position-independent
// executable and then turned into the app's libmain.so, which
// android.app.NativeActivity loads. Its ANativeActivity_onCreate starts the
// runtime on a new thread; main.main runs there and calls Run. Callbacks arrive
// on the activity's main thread, which Go does not own: package mobile
// describes how the two sides talk.
//
// The assembly here reads and writes memory at addresses the platform hands
// out, and calls C functions by address. It is the only place that does.
//
// Build the program with GOOS=linux and -tags android, which selects the
// standard library's Android code (runtime.GOOS is "android") while keeping the
// linker's position-independent internal linking, which GOOS=android offers on
// arm64 only.
package android
