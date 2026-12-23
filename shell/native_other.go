//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package shell

// openNative returns nil where the desktop services are on the session bus.
func openNative() (nativeDesktop, error) { return nil, nil }
