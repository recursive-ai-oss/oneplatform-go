# Tray icon and notifications

Desktop services are in package `shell`. Open one `shell.Desktop` for the program.

```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/shell"
)

func main() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		ctx := context.Background()
		d, err := shell.Open(ctx)
		if err != nil {
			return err
		}
		defer d.Close()
		tray, err := d.NewTray(ctx, shell.TrayOptions{
			ID: "org.example.Sync", Title: "Sync", IconName: "emblem-synchronizing",
			Menu: []menu.Item{{ID: "now", Label: "Sync now"}, {ID: "quit", Label: "Quit"}},
		})
		if err != nil {
			return err // errors.Is(err, shell.ErrUnavailable): no tray
		}
		go func() {
			for e := range tray.Events() {
				if e.Kind != shell.TrayEventMenuItem {
					continue
				}
				switch e.ItemID {
				case "now":
					err := d.Notify(ctx, shell.Notification{ID: "sync", Title: "Synced"})
					if err != nil {
						log.Print(err)
					}
				case "quit":
					app.Post(app.RequestQuit)
				}
			}
		}()
		for ev := range app.Events(ctx) {
			if _, ok := ev.(event.QuitRequested); ok {
				return nil
			}
		}
		return app.Err()
	}, oneplatform.WithAccessoryApp(true))
	if err != nil {
		log.Fatal(err)
	}
}
```

Keep the app's goroutine in the event loop and read the shell's channels on goroutines of your own.

## Notifications

`Notify` shows or, with an ID already on screen, replaces a notification; `CloseNotification` takes it away. Buttons are `Actions`; clicks arrive on `NotificationEvents`.

- Linux: the notification portal, else the desktop's notification server. No tray host or no server is `*UnavailableError`.
- Windows: balloons on the tray icon. A packaged app is started with the click of an earlier run's toast; read it with `ParseToastActivation`.
- macOS: needs an application bundle and the user's permission. `HideInFront` hides it while your program is in front.
- Where the user switched notifications off, the error is `*NotificationsDisabledError`.

The browser has no tray or notifications from this package.
