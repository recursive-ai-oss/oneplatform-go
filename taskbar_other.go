//go:build !linux || android

package oneplatform

func (w *Window) launcherReady() bool { return false }

func (w *Window) updateLauncher() error { return ErrUnsupported }

func (a *App) closeBus() {}
