package backend

// DataClipboard is implemented by clipboards that hold data of any MIME type
// beside text.
type DataClipboard interface {
	// SetData takes ownership of the selection, offering each MIME type; false
	// when it cannot.
	SetData(sel int, items map[string][]byte) bool
	// GetData returns the selection's data of one MIME type, nil when it is not
	// offered.
	GetData(sel int, mime string) ([]byte, error)
}

// TextMIME is the key under which SetData takes text; a clipboard also offers
// it under the other names the window system knows for text.
const TextMIME = "text/plain;charset=utf-8"

// MaxClipboardData is the most bytes SetData is given and GetData returns.
const MaxClipboardData = 64 << 20
