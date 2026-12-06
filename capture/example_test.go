package capture_test

import (
	"context"
	"log"
	"os"

	"recursiveai.org/go/oneplatform/capture"
)

// List the displays and save the primary one as a PNG.
func Example() {
	ctx := context.Background()
	ds, err := capture.Displays(ctx)
	if err != nil {
		log.Fatal(err)
	}
	img, err := capture.Capture(ctx, ds[0].ID)
	if err != nil {
		log.Fatal(err) // a PermissionError means the user declined
	}
	f, err := os.Create("screen.png")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := img.WritePNG(f); err != nil {
		log.Fatal(err)
	}
}
