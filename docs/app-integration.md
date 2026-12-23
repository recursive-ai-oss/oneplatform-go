# Application integration

One running copy, start at login, link schemes, file types, recent documents, and progress on the icon.

## One copy of the program

```go
package main

import (
	"context"
	"log"
	"os"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/shell"
)

func main() {
	instance, err := shell.AcquireLocal(context.Background(), "org.example.Notes", os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	if !instance.Primary() {
		return // the running copy has our arguments
	}
	defer instance.Close()

	err = oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Notes"), oneplatform.WithAppID("org.example.Notes"))
		if err != nil {
			return err
		}
		go func() {
			for later := range instance.Events() {
				app.Post(func() {
					app.DeliverArgs(later.Args)
					if err := win.Activate(later.ActivationToken); err != nil {
						log.Print(err)
					}
				})
			}
		}()
		app.DeliverArgs(os.Args[1:])
		for ev := range app.Events(context.Background()) {
			switch e := ev.(type) {
			case event.URLOpened:
				log.Print("link: ", e.URL)
			case event.DocumentOpened:
				log.Print("file: ", e.Path)
			case event.CloseRequested, event.QuitRequested:
				return win.Close()
			}
		}
		return app.Err()
	}, oneplatform.WithURLSchemes("notes"), oneplatform.WithOpenDocuments(true))
	if err != nil {
		log.Fatal(err)
	}
}
```

`AcquireLocal` works on Linux, Windows and macOS. `Acquire` is the D-Bus form for Linux desktops, which can also be activated by a desktop entry.

Links and files are input from outside the program: check them before use. On macOS the system asks the running application instead of starting it again; read `Desktop.OpenEvents` there.

## Registering, autostart, recent files

```go
package app

import "recursiveai.org/go/oneplatform/shell"

func register() error {
	if err := shell.RegisterURLScheme(shell.URLScheme{Scheme: "notes", AppID: "org.example.Notes"}); err != nil {
		return err
	}
	err := shell.RegisterDocumentTypes(shell.DocumentTypes{
		AppID: "org.example.Notes",
		Types: []shell.DocumentType{{Extension: ".note", MIMEType: "application/x-note", Description: "Note", Defines: true}},
	})
	if err != nil {
		return err
	}
	return shell.EnableAutostart(shell.Autostart{ID: "org.example.Notes", Name: "Notes"})
}

func opened(path string) error {
	return shell.AddRecentDocument(path, "", "Notes")
}
```

- Registering URL schemes and file types works on Linux and Windows. A macOS bundle declares them in `Info.plist` (`InfoPlistURLTypes` writes the scheme entry), and packaged Windows apps in the manifest (`MSIXProtocol`, `MSIXStartupTask`).
- `AutostartState` tells off, on and, on macOS, waiting for the user's approval. `DisableAutostart` removes the entry. In a Flatpak the Background portal is asked (the person may be prompted, and `ErrCanceled` is their refusal).

## Opening things

`Desktop.OpenURL` opens `http`, `https`, `mailto` and `tel` addresses only, so untrusted text cannot start another handler. `OpenPath` opens a file in its default program and `RevealPath` shows it in the file manager.

## Badge and progress

`Window.SetBadgeCount` and `Window.SetTaskbarProgress` work on Windows and macOS, and on Linux docks that listen for the launcher entry signal.

## Permissions

Ask before you use the camera, the microphone, the location or notifications.

```go
package app

import (
	"context"
	"errors"

	"recursiveai.org/go/oneplatform/permission"
)

// mayRecord asks for the microphone. It waits for the user, so call it away
// from the app's goroutine.
func mayRecord(ctx context.Context) (bool, error) {
	status, err := permission.Request(ctx, permission.Microphone)
	if errors.Is(err, permission.ErrUnavailable) {
		return false, nil
	}
	return status == permission.Granted, err
}
```

`Check` reads the status without asking. A refusal is a status (`Denied`, `Restricted`), not an error.

| System | What answers |
|---|---|
| macOS | the system, asking once. A bundle needs `NSCameraUsageDescription`, `NSMicrophoneUsageDescription` or `NSLocationWhenInUseUsageDescription` in `Info.plist`; notifications need a bundle |
| Windows | the privacy switches in Settings; an unpackaged program cannot raise a prompt |
| Linux | `Granted`; in a Flatpak the camera is asked through the camera portal |
| Browser | `Granted`: the page asks when the capability is used |
