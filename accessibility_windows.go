//go:build windows

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/a11y/atspi"
	"recursiveai.org/go/oneplatform/a11y/uia"
)

// uiaWindow is what a Windows window offers a UI Automation bridge.
type uiaWindow interface {
	SetGetObject(fn func(wparam, lparam uintptr) (uintptr, bool))
	UIATitle() string
	OnThread(f func()) bool
}

func attachAccessibility(_ context.Context, w *Window, p a11y.Provider, _ []atspi.Option) (a11y.Bridge, error) {
	uw, ok := w.impl.(uiaWindow)
	if !ok {
		return nil, a11y.ErrUnsupported
	}
	b, err := uia.Attach(uia.Host{HWND: uintptr(w.NativeHandle().Window), Title: uw.UIATitle, SetHook: uw.SetGetObject, OnThread: uw.OnThread}, p)
	if err != nil {
		return nil, err
	}
	return b, nil
}
