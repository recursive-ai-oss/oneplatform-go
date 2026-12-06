// Package linux is the only place the Linux backends call ioctl: the evdev
// requests that read a gamepad's identity, buttons and axis ranges and that
// upload force-feedback effects. The one function that passes a pointer to the
// kernel, ioctl, lives in a file of its own; it pins the buffer, checks that
// the buffer is exactly the size the request encodes, and everything else in
// the package is plain Go over byte slices.
//
// The request numbers use the generic ioctl encoding of the 64-bit Linux
// architectures amd64, arm64, riscv64 and loong64, whose struct sizes this
// package also assumes (input_absinfo 24 bytes, ff_effect 48 bytes). On other
// targets every call returns [ErrUnsupported].
package linux
