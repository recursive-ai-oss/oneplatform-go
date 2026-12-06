package shell_test

import (
	"context"
	"fmt"
	"log"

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

func ExampleInstancePath() {
	fmt.Println(shell.InstancePath("org.example.My-App"))
	// Output: /org/example/My_App
}

func ExampleParentX11() {
	fmt.Println(shell.ParentX11(0x1a2b))
	// Output: x11:1a2b
}

// A tray icon with a menu; events arrive on a channel.
func ExampleDesktop_NewTray() {
	ctx := context.Background()
	d, err := shell.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	tray, err := d.NewTray(ctx, shell.TrayOptions{
		ID: "org.example.App", Title: "Example", IconName: "dialog-information",
		Menu: []shell.MenuItem{{ID: "open", Label: "Open"}, {Kind: shell.MenuSeparator}, {ID: "quit", Label: "Quit"}},
	})
	if err != nil {
		log.Fatal(err) // errors.Is(err, shell.ErrUnavailable) when the desktop has no tray
	}
	for e := range tray.Events() {
		if e.Kind == shell.TrayEventMenuItem && e.ItemID == "quit" {
			return
		}
	}
}

// Show a notification and wait for a button.
func ExampleDesktop_Notify() {
	ctx := context.Background()
	d, err := shell.Open(ctx, shell.WithPortalApp(portalApp("org.example.App")))
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	events, err := d.NotificationEvents(ctx)
	if err != nil {
		log.Fatal(err)
	}
	d.Notify(ctx, shell.Notification{ID: "build", Title: "Build finished", Actions: []shell.NotificationAction{{ID: "open", Label: "Open"}}})
	e := <-events
	fmt.Println(e.ID, e.Action)
}

// Choose files with the portal's dialog.
func ExampleDesktop_OpenFile() {
	ctx := context.Background()
	d, err := shell.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	sel, err := d.OpenFile(ctx, shell.FileDialog{
		Title: "Pick pictures", Multiple: true, CurrentFilter: 0,
		Filters: []shell.FileFilter{{Name: "Images", MIMETypes: []string{"image/png", "image/jpeg"}}},
	})
	if err != nil {
		log.Fatal(err) // shell.ErrCancelled when the user dismissed it
	}
	fmt.Println(sel.Paths)
}

// Bind a global shortcut; the desktop asks the user to confirm it.
func ExampleDesktop_NewShortcutSession() {
	ctx := context.Background()
	d, err := shell.Open(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer d.Close()
	s, err := d.NewShortcutSession(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Bind(ctx, []shell.Shortcut{{ID: "toggle", Description: "Show or hide", Trigger: "CTRL+ALT+k"}}); err != nil {
		log.Fatal(err)
	}
	for e := range s.Events() {
		fmt.Println(e.ID, e.Pressed)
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
