package oneplatform

import (
	"errors"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// Selection names a clipboard.
type Selection uint8

const (
	// SelectionClipboard is the copy and paste clipboard.
	SelectionClipboard Selection = iota
	// SelectionPrimary is the select-and-middle-click selection of X11 and
	// Wayland.
	SelectionPrimary
)

// MaxClipboardText is the largest text the clipboard moves in either
// direction, in bytes; longer text is refused (set) or cut off (get).
const MaxClipboardText = 4 << 20

// Clipboard is the system clipboard. Use it from the app's goroutine; it
// answers other programs' requests while the app pumps events.
type Clipboard struct{ app *App }

func (c *Clipboard) impl() backend.Clipboard { return c.app.be.Clipboard() }

// Available reports whether the clipboard works at all.
func (c *Clipboard) Available() bool { return c.impl() != nil }

// Supports reports whether the selection exists on this system.
func (c *Clipboard) Supports(sel Selection) bool {
	i := c.impl()
	return i != nil && i.Supports(int(sel))
}

// SetText takes ownership of the selection with text. It reports false when
// the text is longer than [MaxClipboardText] or the selection is unavailable.
func (c *Clipboard) SetText(text string, sel Selection) bool {
	i := c.impl()
	if i == nil || len(text) > MaxClipboardText {
		return false
	}
	return i.SetText(int(sel), text)
}

// Text returns the selection's text, or "" when there is none.
func (c *Clipboard) Text(sel Selection) (string, error) {
	i := c.impl()
	if i == nil {
		return "", ErrUnsupported
	}
	return i.GetText(int(sel))
}

// Offered lists the MIME types the selection's owner offers.
func (c *Clipboard) Offered(sel Selection) ([]string, error) {
	i := c.impl()
	if i == nil {
		return nil, ErrUnsupported
	}
	return i.Offered(int(sel))
}

// MaxClipboardData is the largest data [Clipboard.SetData] takes, all media
// types together, and [Clipboard.Data] returns, in bytes.
const MaxClipboardData = 64 << 20

// SetData replaces the selection's contents with data under media types such
// as "image/png", "text/html" or "text/uri-list" (file URIs, one per line).
// Use it for several forms of one copy. It returns [ErrUnsupported] where the
// clipboard carries only text, which today is every system but macOS.
func (c *Clipboard) SetData(items map[string][]byte, sel Selection) error {
	i, ok := c.impl().(backend.DataClipboard)
	if !ok {
		return ErrUnsupported
	}
	if len(items) == 0 || len(items) > 64 {
		return errors.New("oneplatform: between 1 and 64 media types are needed")
	}
	total := 0
	for mime, data := range items {
		if mime == "" || len(mime) > 255 {
			return errors.New("oneplatform: invalid media type")
		}
		if total += len(data); total > MaxClipboardData {
			return errors.New("oneplatform: clipboard data larger than MaxClipboardData")
		}
	}
	return i.SetData(int(sel), items)
}

// Data returns the selection's data of one media type, nil when it offers
// none. It returns [ErrUnsupported] where [Clipboard.SetData] does.
func (c *Clipboard) Data(mime string, sel Selection) ([]byte, error) {
	i, ok := c.impl().(backend.DataClipboard)
	if !ok {
		return nil, ErrUnsupported
	}
	return i.Data(int(sel), mime)
}
