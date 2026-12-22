//go:build darwin && !ios && (amd64 || arm64)

package shell_test

import (
	"context"
	"log"
	"sync/atomic"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/shell"
)

// A menu bar, a status item and a global hotkey on macOS.
func ExampleOpenMac() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		d, err := shell.OpenMac()
		if err != nil {
			return err
		}
		defer d.Close()
		ctx := context.Background()
		if err := d.SetMenuBar([]shell.Menu{{Title: "File", Items: []shell.MenuItem{{ID: "new", Label: "New", Shortcut: "Ctrl+N"}}}}); err != nil {
			return err
		}
		tray, err := d.NewTray(ctx, shell.TrayOptions{Title: "Notes", Menu: []shell.MenuItem{{ID: "quit", Label: "Quit"}}})
		if err != nil {
			return err
		}
		if _, err := d.BindShortcuts(ctx, []shell.Shortcut{{ID: "capture", Trigger: "CTRL+ALT+n"}}); err != nil {
			return err
		}
		// The main goroutine pumps; events are read on another.
		var quit atomic.Bool
		go func() {
			for {
				select {
				case e := <-d.MenuEvents():
					log.Println("menu", e.ItemID)
				case e := <-tray.Events():
					if e.ItemID == "quit" {
						quit.Store(true)
						app.Wake()
						return
					}
				case e := <-d.ShortcutEvents():
					log.Println("hotkey", e.ID, e.Pressed)
				}
			}
		}()
		for !app.QuitRequested() && !quit.Load() {
			if err := app.Pump(ctx, 0); err != nil {
				return err
			}
			for _, ok := app.Next(); ok; _, ok = app.Next() {
			}
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}
