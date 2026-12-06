//go:build !linux && !windows

package gamepad

type backend struct{}

func (m *Manager) startBackend() error { return ErrUnsupportedPlatform }
func (m *Manager) stopBackend() error  { return nil }
func (m *Manager) rescan()             {}
