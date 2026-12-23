//go:build windows

package shell

import (
	"context"
)

// winNative serves a [Desktop] with the Windows shell.
type winNative struct{ *winDesktop }

func openNative() (nativeDesktop, error) {
	d, err := openWindows()
	if err != nil {
		return nil, err
	}
	return winNative{d}, nil
}

func (n winNative) newTray(ctx context.Context, o TrayOptions) (nativeTray, error) {
	t, err := n.NewTray(ctx, o)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (n winNative) bindShortcuts(ctx context.Context, s []Shortcut, on func(ShortcutEvent)) ([]BoundShortcut, func(), error) {
	bound, handles, err := n.bind(ctx, s, on)
	if err != nil {
		return nil, nil, err
	}
	return bound, func() {
		for _, h := range handles {
			n.loop.UnbindHotkey(h)
		}
	}, nil
}

func (n winNative) pressShortcut(id string) bool { return n.PressShortcut(id) }

// PressShortcut sends the event the system sends when the hotkey bound with
// id is pressed, so that its handling runs without a keyboard. It reports
// false when no such hotkey is bound.
func (d *winDesktop) PressShortcut(id string) bool {
	if d.live() != nil {
		return false
	}
	return d.loop.PressHotkey(id)
}
