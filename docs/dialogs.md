# File and colour dialogs

```go
package app

import (
	"context"
	"errors"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/shell"
)

// openPicture asks for a picture without stopping the event loop; done runs on
// the app's goroutine.
func openPicture(a *oneplatform.App, d *shell.Desktop, win *oneplatform.Window, done func(path string, err error)) {
	go func() {
		sel, err := d.OpenFile(context.Background(), shell.FileDialog{
			Title:   "Open picture",
			Parent:  win,
			Filters: []shell.FileFilter{{Name: "Pictures", Globs: []string{"*.png", "*.jpg"}}},
		})
		if errors.Is(err, shell.ErrCanceled) {
			return
		}
		a.Post(func() {
			if err == nil && len(sel.Paths) == 0 {
				err = errors.New("not a local file")
			}
			if err != nil {
				done("", err)
				return
			}
			done(sel.Paths[0], nil)
		})
	}()
}
```

`d` comes from `shell.Open` (see [tray and notifications](tray-and-notifications.md)). `SaveFile` takes a suggested `FileName` and `StartDir`; `OpenFolder` chooses folders; `Multiple` allows several.

- Linux: the desktop's FileChooser portal. Without it the call returns `*UnavailableError`.
- Windows and macOS: the system's dialogs.
- A web page has none from this package: use the page's own `<input type="file">`.

`PickColor` shows the system's colour chooser on Windows and macOS; `ColorPickerAvailable` says whether there is one. `ColorPicker.Changed` hears each colour tried in the macOS panel before it closes.

`PickDate` and `PickOptions` are for phones, which are not in this release: `PickersAvailable` is false.

There is no message box call. Draw your own, or open a window with `WithDialogParent`.
