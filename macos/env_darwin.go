//go:build darwin && !ios && (amd64 || arm64)

package macos

import (
	"os"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Setenv sets a variable for the Go program and in the C environment, which
// the system frameworks and libraries loaded into the process read; a program
// built without cgo has the two apart, and os.Setenv changes only Go's. Set
// variables before creating an App. It is not safe to call while other code
// reads the C environment.
func Setenv(name, value string) error {
	if err := ns.Load(); err != nil {
		return err
	}
	if err := ns.Setenv(name, value); err != nil {
		return err
	}
	return os.Setenv(name, value)
}

// Getenv reads a variable as native code in the process sees it.
func Getenv(name string) (string, bool) {
	if ns.Load() != nil {
		return "", false
	}
	return ns.Getenv(name)
}
