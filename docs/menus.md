# Menus

Context menus, menu bars and tray menus share one description, `menu.Item`.

```go
package app

import (
	"errors"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
)

var bar = []menu.Menu{{Title: "&File", Items: []menu.Item{
	{ID: "open", Label: "&Open…", Shortcut: "Ctrl+O"},
	{Kind: menu.Separator},
	{ID: "quit", Label: "&Quit", Shortcut: "Ctrl+Q"},
}}}

// addMenuBar reports false when the program has to draw its own.
func addMenuBar(win *oneplatform.Window) (bool, error) {
	err := win.SetMenuBar(bar)
	if errors.Is(err, errors.ErrUnsupported) {
		return false, nil
	}
	return err == nil, err
}

func handleMenus(win *oneplatform.Window, ev event.Event, run func(id string)) error {
	switch e := ev.(type) {
	case event.ContextMenuRequested: // right click (on release on Windows), control-click on macOS, Menu key or Shift+F10
		if !win.CanShowContextMenu() {
			return nil // draw your own at e.X, e.Y
		}
		return win.ShowContextMenu([]menu.Item{{ID: "copy", Label: "Copy"}}, e.X, e.Y)
	case event.ContextMenuClosed:
		if e.ID != "" {
			run(e.ID)
		}
	case event.MenuChosen:
		run(e.ID)
	case event.MenuHostChanged: // Linux: the global menu came or went
		_, err := addMenuBar(win)
		return err
	}
	return nil
}
```

`e.X` and `e.Y` are NaN when the keyboard asked: open the menu at the caret or the focused item.

| | Windows | macOS | Linux | Browser |
|---|---|---|---|---|
| Context menu from the system | yes | yes | no | no |
| Menu bar | in the window | at the top of the screen | the desktop's global menu, where there is one | no |

- On macOS a `Ctrl` shortcut in a menu is Command; write `MacCtrl` to keep it Control.
- On Linux the desktop shows the global menu's items but does not run their shortcuts: handle those keys yourself.
- Menus do not flip their own check marks. Set the menu again.
- A menu at a screen position with no window is `shell.Desktop.PopUpMenu`, macOS only.
- Tray menus are in [tray and notifications](tray-and-notifications.md).
