//go:build darwin && !ios && (amd64 || arm64)

package shell_test

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/shell"
)

// A menu bar, a status item and a global hotkey on macOS.
func Example_macos() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		ctx := context.Background()
		d, err := shell.Open(ctx)
		if err != nil {
			return err
		}
		defer d.Close()
		win, err := app.NewWindow()
		if err != nil {
			return err
		}
		if err := win.SetMenuBar([]menu.Menu{{Title: "File", Items: []menu.Item{{ID: "new", Label: "New", Shortcut: "Ctrl+N"}}}}); err != nil {
			return err
		}
		tray, err := d.NewTray(ctx, shell.TrayOptions{Title: "Notes", Menu: []menu.Item{{ID: "quit", Label: "Quit"}}})
		if err != nil {
			return err
		}
		hotkeys, err := d.NewShortcutSession(ctx)
		if err != nil {
			return err
		}
		if _, err := hotkeys.Bind(ctx, []shell.Shortcut{{ID: "capture", Trigger: "CTRL+ALT+n"}}); err != nil {
			return err
		}
		// The main goroutine pumps; channels are read on others, which hand
		// what arrives back with Post.
		go func() {
			for e := range tray.Events() {
				if e.ItemID == "quit" {
					app.Post(app.RequestQuit)
				}
			}
		}()
		go func() {
			for e := range hotkeys.Events() {
				app.Post(func() { log.Println("hotkey", e.ID, e.Pressed) })
			}
		}()
		for ev := range app.Events(ctx) {
			switch ev := ev.(type) {
			case event.MenuChosen:
				log.Println("menu", ev.ID)
			case event.QuitRequested:
				return nil
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
