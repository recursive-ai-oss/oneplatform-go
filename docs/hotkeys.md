# Global hotkeys

A global hotkey reaches your program whichever program has the focus.

```go
package app

import (
	"context"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/shell"
)

// bindRecord calls toggle, on the app's goroutine, each time the hotkey goes
// down. Close the session to unbind.
func bindRecord(a *oneplatform.App, d *shell.Desktop, toggle func()) (*shell.ShortcutSession, error) {
	ctx := context.Background()
	s, err := d.NewShortcutSession(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.Bind(ctx, []shell.Shortcut{{ID: "record", Description: "Start or stop recording", Trigger: "Ctrl+Alt+R"}}); err != nil {
		s.Close()
		return nil, err
	}
	go func() {
		for e := range s.Events() {
			if e.Pressed {
				a.Post(toggle)
			}
		}
	}()
	return s, nil
}
```

`Bind` may wait for the user, so call this from a goroutine of its own.

- Linux: the GlobalShortcuts portal. The desktop asks the user, who may choose another combination; `BoundShortcut.Trigger` says which. A desktop without the portal answers `*UnavailableError`.
- Windows and macOS: registered with the system directly.
- Browser: none.
