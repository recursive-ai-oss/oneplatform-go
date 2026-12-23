package shell

import (
	"context"
	"image"

	"recursiveai.org/go/oneplatform/menu"
)

// nativeDesktop serves a [Desktop] on a system whose services are not on a
// session bus. A Desktop that has one passes every service call to it.
type nativeDesktop interface {
	Close() error
	Notify(context.Context, Notification) error
	CloseNotification(context.Context, string) error
	NotificationEvents() <-chan NotificationEvent
	OpenFile(context.Context, FileDialog) (FileSelection, error)
	OpenFolder(context.Context, FileDialog) (FileSelection, error)
	SaveFile(context.Context, FileDialog) (FileSelection, error)
	OpenURL(context.Context, string) error
	OpenPath(context.Context, string) error
	RevealPath(context.Context, string) error
	newTray(context.Context, TrayOptions) (nativeTray, error)
	// bindShortcuts binds global hotkeys that report to on; release frees
	// the ones this call bound.
	bindShortcuts(ctx context.Context, s []Shortcut, on func(ShortcutEvent)) (bound []BoundShortcut, release func(), err error)
	// pressShortcut sends the system's own "pressed" event of a bound hotkey.
	pressShortcut(id string) bool
}

// nativeTray is the icon of a nativeDesktop.
type nativeTray interface {
	Events() <-chan TrayEvent
	Update(TrayOptions)
	SetMenu([]menu.Item)
	Bounds() (image.Rectangle, bool)
	Choose(path ...string) bool
	Close() error
}
