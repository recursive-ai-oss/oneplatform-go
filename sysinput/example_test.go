package sysinput_test

import (
	"context"
	"log"
	"recursiveai.org/go/oneplatform/event"

	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/sysinput"
)

// Open the system's input, click somewhere, and press a shortcut.
func Example() {
	ctx := context.Background()
	in, err := sysinput.Open(ctx)
	if err != nil {
		log.Fatal(err) // an UnavailableError or PermissionError says what to fix
	}
	defer in.Close()

	if err := in.ClickAt(ctx, 400, 300, event.ButtonLeft); err != nil {
		log.Fatal(err)
	}
	if err := in.TypeText(ctx, "Hello é€"); err != nil {
		log.Fatal(err)
	}
	in.Key(ctx, keys.KeyLeftControl, true)
	in.KeyPress(ctx, keys.KeyS)
	in.Key(ctx, keys.KeyLeftControl, false)
}
