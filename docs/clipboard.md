# Clipboard

```go
package app

import (
	"errors"

	"recursiveai.org/go/oneplatform"
)

// copyRich offers the same content as text and as HTML.
func copyRich(a *oneplatform.App) error {
	err := a.Clipboard().SetData(map[string][]byte{
		oneplatform.MIMEText: []byte("Hello"),
		"text/html":          []byte("<b>Hello</b>"),
	})
	if errors.Is(err, errors.ErrUnsupported) { // a text-only clipboard
		err = a.Clipboard().SetText("Hello")
	}
	return err
}

// pastePicture returns the PNG on the clipboard, or nil when it holds none.
func pastePicture(a *oneplatform.App) ([]byte, error) {
	return a.Clipboard().Data("image/png")
}
```

`SetText` and `Text` move plain text. `Offered` lists the types on the clipboard now. Use the clipboard from the app's goroutine.

| Content | MIME type |
|---|---|
| Plain text (UTF-8) | `text/plain` |
| HTML fragment | `text/html` |
| Files | `text/uri-list` of `file:` URIs |
| Picture | `image/png` |
| Your own format | its own media type |

Text is at most `MaxClipboardText` (4 MiB) and everything together at most `MaxClipboardData`.

## Systems

- X11 and Wayland: your program answers other programs' requests while it pumps events. `App.PrimarySelection` is the middle-click selection.
- Windows and macOS: the standard formats are written alongside your types, so other programs can paste them.
- Browser: writes need a user gesture, and `SetData` cannot tell when the browser refused. Reads return what the program last wrote or the user last pasted into the page.
