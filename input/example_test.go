package input_test

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform/input"
	"recursiveai.org/go/oneplatform/keys"
)

// Open the system's input, click somewhere, and press a shortcut.
func Example() {
	ctx := context.Background()
	in, err := input.Open(ctx)
	if err != nil {
		log.Fatal(err) // an UnavailableError or PermissionError says what to fix
	}
	defer in.Close()

	if err := in.ClickAt(ctx, 400, 300, input.Left); err != nil {
		log.Fatal(err)
	}
	if err := in.TypeText(ctx, "Hello é€"); err != nil {
		log.Fatal(err)
	}
	in.Key(ctx, keys.KeyLeftControl, true)
	in.KeyPress(ctx, keys.KeyS)
	in.Key(ctx, keys.KeyLeftControl, false)
}
