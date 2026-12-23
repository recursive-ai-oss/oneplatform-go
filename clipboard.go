package oneplatform

import (
	"errors"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// The two clipboards, as the backends number them.
const (
	selectionClipboard = iota
	selectionPrimary
)

// MaxClipboardText is the largest text the clipboard moves in either
// direction, in bytes; longer text is refused (set) or cut off (get).
const MaxClipboardText = 4 << 20

// Errors of [Clipboard]; test with errors.Is. A clipboard that is not there, or
// holds text only, answers with [ErrUnsupported].
var (
	// ErrClipboardTooLarge means the content is over [MaxClipboardText] or
	// [MaxClipboardData].
	ErrClipboardTooLarge = errors.New("oneplatform: too much for the clipboard")
	// ErrClipboardContent means there is nothing to offer, or something that
	// cannot be offered: more than 64 items, a name that is not a media type,
	// two names for text, or only an "image/png" that is not a PNG.
	ErrClipboardContent = errors.New("oneplatform: not clipboard content")
	// ErrClipboardRefused means the system did not give the program the
	// clipboard. It matches [ErrPlatform].
	ErrClipboardRefused error = &PlatformError{Message: "oneplatform: the system did not take the clipboard content"}
)

// Clipboard is the system clipboard ([App.Clipboard]) or the primary selection
// ([App.PrimarySelection]). Use it from the app's goroutine; it answers other
// programs' requests while the app pumps events.
type Clipboard struct {
	app *App
	sel int
}

// impl returns the backend's clipboard, or nil when this one does not exist.
func (c *Clipboard) impl() backend.Clipboard {
	i := c.app.be.Clipboard()
	if i == nil || !i.Supports(c.sel) {
		return nil
	}
	return i
}

// Available reports whether this clipboard exists on this system. The primary
// selection does on X11 and most Wayland compositors.
func (c *Clipboard) Available() bool { return c.impl() != nil }

// SetText takes ownership of the clipboard with text.
func (c *Clipboard) SetText(text string) error {
	i := c.impl()
	switch {
	case i == nil:
		return ErrUnsupported
	case len(text) > MaxClipboardText:
		return ErrClipboardTooLarge
	case !i.SetText(c.sel, text):
		return ErrClipboardRefused
	}
	return nil
}

// Text returns the clipboard's text, or "" when it holds none.
func (c *Clipboard) Text() (string, error) {
	i := c.impl()
	if i == nil {
		return "", ErrUnsupported
	}
	return i.GetText(c.sel)
}

// Offered lists the MIME types the clipboard's owner offers, as it names them.
func (c *Clipboard) Offered() ([]string, error) {
	i := c.impl()
	if i == nil {
		return nil, ErrUnsupported
	}
	return i.Offered(c.sel)
}
