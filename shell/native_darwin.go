//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"os"
	"path/filepath"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// macNative serves a [Desktop] with AppKit.
type macNative struct{ *macDesktop }

func openNative() (nativeDesktop, error) {
	d, err := openMac()
	if err != nil {
		return nil, err
	}
	return macNative{d}, nil
}

func (n macNative) newTray(ctx context.Context, o TrayOptions) (nativeTray, error) {
	t, err := n.NewTray(ctx, o)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (n macNative) bindShortcuts(ctx context.Context, s []Shortcut, on func(ShortcutEvent)) ([]BoundShortcut, func(), error) {
	bound, numbers, err := n.bind(ctx, s, on)
	if err != nil {
		return nil, nil, err
	}
	return bound, func() { _ = n.soon(func() { n.unbind(numbers) }) }, nil
}

func (n macNative) pressShortcut(id string) bool { return n.PressShortcut(id) }

// OpenPath opens a file or folder in the program the user chose for it
// (NSWorkspace openURL:). A missing path is an error matching
// [io/fs.ErrNotExist].
func (d *macDesktop) OpenPath(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	opened := false
	err = d.do(ctx, func() {
		opened = ns.Bool(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "openURL:", fileURL(abs))
	})
	if err == nil && !opened {
		err = macUnavailable("macOS handler for "+abs, "a program registered for the file", nil)
	}
	return err
}

// RevealPath shows a file selected in the Finder. A missing path is an error
// matching [io/fs.ErrNotExist].
func (d *macDesktop) RevealPath(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	return d.do(ctx, func() {
		ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "activateFileViewerSelectingURLs:", ns.Array(fileURL(abs)))
	})
}

func fileURL(path string) ns.ID {
	return ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(path))
}
