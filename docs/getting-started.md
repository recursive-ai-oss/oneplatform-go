# Getting started

You need Go 1.24 or later. There is no C compiler, SDK or system package to install: the library is pure Go and builds with `CGO_ENABLED=0`.

```
mkdir hello && cd hello
go mod init example.org/hello
go get recursiveai.org/go/oneplatform
```

Save this as `main.go`:

```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/keys"
)

func main() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Hello"), oneplatform.WithSize(640, 400))
		if err != nil {
			return err
		}
		for ev := range app.Events(context.Background()) {
			switch e := ev.(type) {
			case event.Resize: // one arrives with the new window
				if err := win.FillSolid(0xff336699); err != nil {
					return err
				}
			case event.Key:
				if e.Down && e.Key == keys.KeyEscape {
					return win.Close()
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

```
go run .
```

A blue window opens. Escape or the close button ends the program.

## What happened

- [`Run`](event-loop.md) locks the goroutine to its operating-system thread, connects to the window system and closes it when your function returns. Call it from `main`.
- `NewWindow` opens a decorated, resizable window. Sizes are logical pixels, so it looks the same size on every screen.
- `Events` yields what happens. Events are plain values; switch on the type.
- `FillSolid` paints one colour. To draw your own pixels, or to use the GPU, see [drawing](drawing.md).

## Other systems

The same program builds for each desktop from any of them:

```
GOOS=windows GOARCH=amd64 go build -ldflags=-H=windowsgui .
GOOS=darwin GOARCH=arm64 go build .
```

For a web page, see [browser](browser.md).

If you want HTML and CSS components instead of pixels, use [oneapp](https://pkg.go.dev/recursiveai.org/go/oneapp), which is built on this library.
