package oneplatform

import (
	"bytes"
	"fmt"
	"mime"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
)

// MaxClipboardData is the most bytes, over all MIME types, that
// [Clipboard.SetData] takes and [Clipboard.Data] returns.
const MaxClipboardData = backend.MaxClipboardData

// MIMEText is the MIME type of plain text. [Clipboard.SetData] and
// [Clipboard.Data] take it with or without "charset=utf-8"; the text is UTF-8.
const MIMEText = event.MIMEText

// textKey returns the name the backends use for mimeType: one name for plain
// UTF-8 text, however it was written.
func textKey(mimeType string) string {
	t, params, err := mime.ParseMediaType(mimeType)
	if err == nil && t == MIMEText {
		if cs, ok := params["charset"]; len(params) == 0 || len(params) == 1 && ok && strings.EqualFold(cs, "utf-8") {
			return backend.TextMIME
		}
	}
	return mimeType
}

// SetData takes ownership of the clipboard, offering the same content under
// several MIME types: text under [MIMEText], an HTML fragment under
// "text/html", files as a "text/uri-list" of file: URIs, a picture under
// "image/png". An "image/png" item that does not begin with the PNG signature
// is left out, so that no program is offered a picture it cannot read. Where
// the system knows other forms of them they are written too: on Windows HTML
// goes as "HTML Format", files as CF_HDROP, a picture as "PNG" with a bitmap
// beside it, and any other type under its own name.
//
// In a browser the system clipboard takes plain text, HTML and PNG, and may
// refuse them outside a user's gesture, which SetData cannot report; other
// types are kept within the page. A clipboard that holds text only answers
// [ErrUnsupported]; see also [ErrClipboardContent], [ErrClipboardTooLarge] and
// [ErrClipboardRefused].
func (c *Clipboard) SetData(items map[string][]byte) error {
	i, ok := c.impl().(backend.DataClipboard)
	if !ok {
		return ErrUnsupported
	}
	if len(items) == 0 || len(items) > 64 {
		return ErrClipboardContent
	}
	offer, n := make(map[string][]byte, len(items)), 0
	for m, b := range items {
		if !isMediaType(m) {
			return fmt.Errorf("%w: %.80q is not a media type", ErrClipboardContent, m)
		}
		if n += len(b); n > MaxClipboardData {
			return ErrClipboardTooLarge
		}
		if m == "image/png" && !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
			continue
		}
		key := textKey(m)
		if _, twice := offer[key]; twice {
			return fmt.Errorf("%w: two names for text", ErrClipboardContent)
		}
		offer[key] = b
	}
	switch {
	case len(offer) == 0:
		return ErrClipboardContent
	case !i.SetData(c.sel, offer):
		return ErrClipboardRefused
	}
	return nil
}

// Data returns the clipboard's content of one MIME type, or nil when it is not
// offered. A browser page does not read the system clipboard unprompted: there
// Data returns what the program last wrote or the user last pasted into the
// page, a pasted picture once it has been read, a moment after the paste. A clipboard that holds text only answers [ErrUnsupported] for
// anything but [MIMEText].
func (c *Clipboard) Data(mimeType string) ([]byte, error) {
	if textKey(mimeType) == backend.TextMIME {
		// Text goes by several names; GetText knows them all.
		s, err := c.Text()
		if err != nil || s == "" {
			return nil, err
		}
		return []byte(s), nil
	}
	i, ok := c.impl().(backend.DataClipboard)
	if !ok {
		return nil, ErrUnsupported
	}
	b, err := i.GetData(c.sel, mimeType)
	if len(b) > MaxClipboardData {
		return nil, err
	}
	return b, err
}

// isMediaType reports whether name is "type/subtype" with any parameters.
func isMediaType(name string) bool {
	if len(name) > 255 {
		return false
	}
	t, _, err := mime.ParseMediaType(name)
	return err == nil && strings.Contains(t, "/")
}
