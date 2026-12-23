# Testing without a screen

The headless backend has windows with no display, and an injector that delivers input the way a window system would. Put your program's logic behind a function that takes an `App`, and test it in CI.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

func main() {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()
	win, err := app.NewWindow(oneplatform.WithSize(400, 300))
	if err != nil {
		log.Fatal(err)
	}

	in := app.Injector()
	in.Text(win, "hi")
	in.KeyPress(win, keys.KeyEnter)
	if err := app.Wait(context.Background()); err != nil {
		log.Fatal(err)
	}
	for ev, ok := app.Next(); ok; ev, ok = app.Next() {
		switch e := ev.(type) {
		case event.Text:
			fmt.Println("typed", e.Text)
		case event.Key:
			if e.Down {
				fmt.Println("pressed Enter:", e.Key == keys.KeyEnter)
			}
		}
	}
}
```

The injector also moves the pointer, scrolls, touches, pinches, drags files over a window, picks menu items (with `WithHeadlessMenus`) and writes autofill values.

For desktop services, `shell.Open(ctx, shell.WithStandIn(shell.NewStandIn()))` keeps tray icons and notifications in memory, lets the test answer file dialogs and press hotkeys, and records what the program asked to open. `power.Simulated`, `speech.WithSilentOutput` and `App.OverrideAppearance` do the same for their services.

The headless backend does not check how anything looks on a real desktop.
