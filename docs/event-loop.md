# The event loop and threads

An `App` and its windows belong to one goroutine: the one that pumps events. Do slow work elsewhere and bring the result back with `App.Post`.

```go
package main

import (
	"context"
	"log"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func main() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Loading"))
		if err != nil {
			return err
		}
		go func() {
			time.Sleep(2 * time.Second) // something slow
			app.Post(func() { win.SetTitle("Ready") })
		}()
		for ev := range app.Events(context.Background()) {
			switch ev.(type) {
			case event.Resize:
				if err := win.FillSolid(0xff202020); err != nil {
					return err
				}
			case event.CloseRequested, event.QuitRequested:
				return win.Close()
			}
		}
		return app.Err()
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

## Three ways to pump

- `App.Events(ctx)` yields events until the context ends, the app closes or you stop. Check `App.Err` afterwards.
- `App.Wait(ctx)` blocks until something happens, then `App.Next` takes events one at a time.
- `App.Poll()` takes what is ready and returns at once, for a loop that draws every frame anyway.

A program that waits uses no processor time while nothing happens. There is no frame loop unless you write one; redraw when something changed.

## From other goroutines

Only two methods may be called from another goroutine:

- `App.Post(f)` queues `f` to run on the app's goroutine. It does not wait for `f`. It reports false once the app is closed.
- `App.Wake()` makes a blocked `Wait` or `Events` return.

Do not block the app's goroutine on a channel or a system dialog. On macOS and Windows that stops the program.

## Loops the system owns

- While the user drags a window's edge on macOS, `Wait` does not return. Draw from `Window.SetResizeHandler` to keep the content current.
- While a context menu is open, the system runs a loop of its own. `App.SetMenuLoopHandler` keeps your program going on macOS.

## Ending

`event.CloseRequested` asks for one window to close; it stays open until you call `Close`. `event.QuitRequested` asks the whole program to quit (Cmd-Q on macOS, the end of a session, or `App.RequestQuit`). `event.Lifecycle` with `event.SessionEnding` says the user is logging out or the machine is shutting down: save your state at once. Linux reports it from logind (X11 and Wayland; `ONEPLATFORM_NO_SESSION_WATCH=1` turns it off), and takes no lock to delay the shutdown.
