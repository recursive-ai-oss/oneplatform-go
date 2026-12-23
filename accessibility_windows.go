//go:build windows

package oneplatform

import (
	"context"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/uia"
)

// uiaWindow is what a Windows window offers a UI Automation bridge.
type uiaWindow interface {
	SetGetObject(fn func(wparam, lparam uintptr) (uintptr, bool))
	UIATitle() string
	OnThread(f func()) bool
}

func attachAccessibility(_ context.Context, w *Window, p a11y.Provider, set a11y.Settings) (a11y.Bridge, error) {
	uw, ok := w.impl.(uiaWindow)
	if !ok {
		return nil, a11y.ErrUnsupported
	}
	title := uw.UIATitle
	if set.Title != "" {
		title = func() string { return set.Title }
	}
	b, err := uia.Attach(uia.Host{HWND: uintptr(w.NativeHandle().Window), Title: title, SetHook: uw.SetGetObject, OnThread: uw.OnThread,
		OnActive: activation(set)}, p)
	if err != nil {
		return nil, err
	}
	return b, nil
}
