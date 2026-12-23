//go:build !linux && !windows && !(darwin && !ios && (amd64 || arm64))

package gamepad

type backend struct{}

func (m *Manager) startBackend() error { return ErrUnsupportedPlatform }
func (m *Manager) stopBackend() error  { return nil }
func (m *Manager) rescan()             {}
