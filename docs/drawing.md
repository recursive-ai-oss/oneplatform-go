# Drawing

The library opens windows and shows pixels; it does not draw shapes or text.

```go
package main

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

// draw presents a gradient the size of the window.
func draw(win *oneplatform.Window) error {
	w, h := win.PixelSize() // physical pixels
	if w == 0 || h == 0 {
		return nil
	}
	pix := make([]byte, 4*w*h)
	for y := range h {
		for x := range w {
			p := pix[4*(y*w+x):]
			p[0], p[1], p[2], p[3] = byte(255*x/w), byte(255*y/h), 0, 255 // B, G, R, A
		}
	}
	return win.Present(oneplatform.Frame{Pix: pix, Width: w, Height: h, Stride: 4 * w})
}

func main() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Gradient"))
		if err != nil {
			return err
		}
		for ev := range app.Events(context.Background()) {
			switch ev.(type) {
			case event.Resize, event.ScaleChanged:
				if err := draw(win); err != nil {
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

- A frame is BGRA with premultiplied alpha, `PixelSize` pixels, rows top to bottom.
- `Frame.Damage` lists the rectangles that changed, so only those are sent to the screen. None means all of it.
- `Window.PresentWouldBlock` says whether `Present` would wait for the window system now.

## Drawing with the GPU

The library does not import a GPU library; it gives one what it needs.

- Windows, macOS and the browser: `Window.NativeHandle` returns the window's handle (in a page, `browser.Canvas(handle)` gives the canvas). Open the window with `WithSoftwareSurface(false)`, the default, and create your surface from it.
- Linux: there are no libwayland or Xlib pointers to give. Render into dma-bufs and hand them to `Window.PresentDMABuf`. `Window.DMABufFormats` lists what the window system imports, and `CanPresentDMABuf` says whether it can at all. Where it cannot, read the frame back and use `Present`.
