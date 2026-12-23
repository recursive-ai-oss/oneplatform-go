package shell_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/shell"
)

func ExampleValidateURL() {
	fmt.Println(shell.ValidateURL("https://example.org/a?b=1"))
	fmt.Println(shell.ValidateURL("file:///etc/passwd"))
	// Output:
	// <nil>
	// shell: not an absolute http, https, mailto or tel address
}

func ExampleFileURIPath() {
	p, ok := shell.FileURIPath("file:///tmp/caf%C3%A9%20menu.txt")
	fmt.Println(p, ok)
	// Output: /tmp/café menu.txt true
}

// A dialog for a window this library did not make.
func ExampleParentFunc() {
	var p shell.Parent = shell.ParentFunc(func() string { return "x11:1a2b" })
	fmt.Println(p.PortalParent())
	// Output: x11:1a2b
}

// A tray icon with a menu. The app's goroutine stays in the event loop;
// choices arrive on a channel, read on a goroutine of its own, and App.Post
// brings them back. On macOS and Windows, waiting for a channel or a dialog on
// the app's goroutine stops the program.
func ExampleDesktop_NewTray() {
	// The stand-in keeps the icon in memory, so that this example runs anywhere
	// and can choose from the menu itself. Leave it out for the system's tray.
	standIn := shell.NewStandIn()
	err := oneplatform.Run(func(app *oneplatform.App) error {
		d, err := shell.Open(context.Background(), shell.WithStandIn(standIn))
		if err != nil {
			return err
		}
		defer d.Close()

		tray, err := d.NewTray(context.Background(), shell.TrayOptions{
			ID: "org.example.App", Title: "Example", IconName: "dialog-information",
			Menu: []menu.Item{{ID: "open", Label: "Open"}, {Kind: menu.Separator}, {ID: "quit", Label: "Quit"}},
		})
		if err != nil {
			return err // errors.Is(err, shell.ErrUnavailable): the desktop has no tray
		}
		go func() {
			for e := range tray.Events() {
				app.Post(func() {
					if e.Kind == shell.TrayEventMenuItem {
						fmt.Println("chose", e.ItemID)
						if e.ItemID == "quit" {
							app.RequestQuit()
						}
					}
				})
			}
		}()
		tray.Choose("Quit") // what a click on the item does

		for ev := range app.Events(context.Background()) {
			if _, ok := ev.(event.QuitRequested); ok {
				return nil
			}
		}
		return app.Err()
	}, oneplatform.WithBackend(oneplatform.BackendHeadless)) // leave this out in a real program
	if err != nil {
		log.Fatal(err)
	}
	// Output: chose quit
}

// A notification with a button.
func ExampleDesktop_Notify() {
	standIn := shell.NewStandIn() // in memory; leave it out to show the notification
	err := oneplatform.Run(func(app *oneplatform.App) error {
		d, err := shell.Open(context.Background(), shell.WithStandIn(standIn))
		if err != nil {
			return err
		}
		defer d.Close()

		events := d.NotificationEvents()
		go func() {
			for e := range events {
				app.Post(func() {
					if !e.Closed {
						fmt.Println("clicked", e.ID, e.Action)
						app.RequestQuit()
					}
				})
			}
		}()
		go func() {
			// Showing may wait for the system, or ask the person first.
			err := d.Notify(context.Background(), shell.Notification{
				ID: "build", Title: "Build finished",
				Actions: []shell.NotificationAction{{ID: "open", Label: "Open"}},
			})
			app.Post(func() {
				if err != nil {
					log.Print(err)
					app.RequestQuit()
					return
				}
				standIn.ClickNotification("build", "open") // the person, in this example
			})
		}()

		for ev := range app.Events(context.Background()) {
			if _, ok := ev.(event.QuitRequested); ok {
				return nil
			}
		}
		return app.Err()
	}, oneplatform.WithBackend(oneplatform.BackendHeadless)) // leave this out in a real program
	if err != nil {
		log.Fatal(err)
	}
	// Output: clicked build open
}

// A file dialog for a window. It waits for the person, so it runs on a
// goroutine and posts the answer.
func ExampleDesktop_OpenFile() {
	standIn := shell.NewStandIn() // answers in memory; leave it out for the system's dialog
	err := oneplatform.Run(func(app *oneplatform.App) error {
		d, err := shell.Open(context.Background(), shell.WithStandIn(standIn))
		if err != nil {
			return err
		}
		defer d.Close()

		win, err := app.NewWindow(oneplatform.WithTitle("Pictures"))
		if err != nil {
			return err
		}
		go func() {
			sel, err := d.OpenFile(context.Background(), shell.FileDialog{
				Parent: win, Title: "Pick pictures", Multiple: true,
				Filters: []shell.FileFilter{{Name: "Images", MIMETypes: []string{"image/png", "image/jpeg"}}},
			})
			app.Post(func() {
				switch {
				case errors.Is(err, shell.ErrCanceled):
					fmt.Println("canceled")
				case err != nil:
					log.Print(err)
				default:
					fmt.Println(len(sel.Paths), "chosen")
				}
				app.RequestQuit()
			})
		}()
		// The person, in this example: dismiss the dialog once it is up.
		go func() {
			for standIn.CancelDialog(0) != nil {
				time.Sleep(time.Millisecond)
			}
		}()

		for ev := range app.Events(context.Background()) {
			if _, ok := ev.(event.QuitRequested); ok {
				return nil
			}
		}
		return app.Err()
	}, oneplatform.WithBackend(oneplatform.BackendHeadless)) // leave this out in a real program
	if err != nil {
		log.Fatal(err)
	}
	// Output: canceled
}

// Bind a global shortcut; the desktop asks the person to confirm it, so both
// the asking and the waiting happen off the app's goroutine.
func ExampleDesktop_NewShortcutSession() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		d, err := shell.Open(context.Background())
		if err != nil {
			return err
		}
		defer d.Close()

		go func() {
			ctx := context.Background()
			s, err := d.NewShortcutSession(ctx)
			if err == nil {
				_, err = s.Bind(ctx, []shell.Shortcut{{ID: "toggle", Description: "Show or hide", Trigger: "CTRL+ALT+k"}})
			}
			if err != nil {
				app.Post(func() { log.Print(err) })
				return
			}
			// Closing the Desktop ends the session and this loop.
			for e := range s.Events() {
				app.Post(func() { fmt.Println(e.ID, e.Pressed) })
			}
		}()

		for ev := range app.Events(context.Background()) {
			if _, ok := ev.(event.QuitRequested); ok {
				return nil
			}
		}
		return app.Err()
	})
	if err != nil {
		log.Fatal(err)
	}
}

// Hand a second launch's arguments to the running copy.
func ExampleAcquire() {
	ctx := context.Background()
	in, err := shell.Acquire(ctx, "org.example.App", []string{"file:///tmp/a.txt"})
	if err != nil {
		log.Fatal(err)
	}
	defer in.Close()
	if !in.Primary() {
		return // the first copy was told; this one exits
	}
	for a := range in.Events() {
		fmt.Println(a.Kind == shell.OpenRequest, a.URIs)
	}
}

func ExampleEnableAutostart() {
	err := shell.EnableAutostart(shell.Autostart{ID: "org.example.App", Name: "Example", Exec: "/usr/bin/example --background"})
	if err != nil {
		log.Fatal(err)
	}
}
