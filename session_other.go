//go:build !linux || android

package oneplatform

func watchSession(*App) (stop func()) { return func() {} }
