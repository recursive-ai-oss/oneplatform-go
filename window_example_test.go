package oneplatform_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

// A program's window loop. Run holds the goroutine that uses the App, work
// that takes time runs on another, and App.Post brings its result back.
func Example_windowLoop() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Hello"), oneplatform.WithSize(320, 200))
		if err != nil {
			return err
		}
		color := uint32(0xff808080) // grey while loading
		go func() {
			loaded := uint32(0xff336699) // something slow
			app.Post(func() {
				// Back on the app's goroutine: the window may be used.
				color = loaded
				if err := win.FillSolid(color); err != nil {
					log.Print(err)
				}
				fmt.Println("loaded")
				app.RequestQuit() // only so that this example ends
			})
		}()
		for ev := range app.Events(context.Background()) {
			switch ev.(type) {
			case event.Resize: // the first one comes with the new window: draw
				if err := win.FillSolid(color); err != nil {
					return err
				}
			case event.CloseRequested, event.QuitRequested:
				return win.Close()
			}
		}
		return app.Err()
	}, oneplatform.WithBackend(oneplatform.BackendHeadless)) // leave this out to see the window
	if err != nil {
		log.Fatal(err)
	}
	// Output: loaded
}

// Text read on another goroutine goes to the clipboard through App.Post: the
// clipboard, like a window, belongs to the app's goroutine.
func ExampleClipboard_SetText() {
	name := filepath.Join(os.TempDir(), "oneplatform-example.txt")
	if err := os.WriteFile(name, []byte("copied"), 0o600); err != nil {
		log.Fatal(err)
	}
	defer os.Remove(name)

	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()
	done := false
	go func() {
		data, err := os.ReadFile(name)
		app.Post(func() {
			defer func() { done = true }()
			if err == nil {
				err = app.Clipboard().SetText(string(data))
			}
			if err != nil {
				log.Print(err)
			}
		})
	}()
	// A program's event loop does this waiting.
	for !done {
		if err := app.Wait(context.Background()); err != nil {
			log.Fatal(err)
		}
	}
	text, err := app.Clipboard().Text()
	fmt.Println(text, err)
	// Output: copied <nil>
}
