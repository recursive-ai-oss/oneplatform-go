# Screenshots and displays

```go
package main

import (
	"context"
	"log"
	"os"

	"recursiveai.org/go/oneplatform/capture"
)

func main() {
	ctx := context.Background()
	displays, err := capture.Displays(ctx)
	if err != nil {
		log.Fatal(err)
	}
	img, err := capture.Capture(ctx, displays[0].ID)
	if err != nil {
		log.Fatal(err) // says what is missing and how to get it
	}
	f, err := os.Create("screen.png")
	if err != nil {
		log.Fatal(err)
	}
	if err := img.WritePNG(f); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}
```

| System | How | Notes |
|---|---|---|
| X11 | RandR monitors, root window | under Xwayland only X windows show |
| Wayland | Screenshot portal | one image of the whole desktop; may ask the user |
| Windows | the composed screen | |
| macOS | ScreenCaptureKit | needs the Screen Recording permission |
| Browser | none | |

`CaptureRect` (Windows, macOS 15.2), `CaptureRegion` and `CaptureWindow` (Windows) take part of the screen. `ScreenshotFile` leaves the picture as a file, and on Linux can let the user choose what to capture (`WithInteractive`). To draw a window's own pixels, keep the frame you presented.
