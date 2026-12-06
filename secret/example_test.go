package secret_test

import (
	"context"
	"errors"
	"fmt"

	"recursiveai.org/go/oneplatform/secret"
)

// Store a token in the user's default keyring and read it back. The keyring may show its own
// unlock prompt; the context bounds how long the call waits for the user.
func Example() {
	ctx := context.Background()
	c, err := secret.Open(ctx)
	if errors.Is(err, secret.ErrUnavailable) {
		fmt.Println("no keyring in this session")
		return
	}
	if err != nil {
		fmt.Println(err)
		return
	}
	defer c.Close()
	attrs := map[string]string{"app": "example", "user": "ada"}
	if _, err := c.Store(ctx, "Example token", attrs, []byte("s3cret")); err != nil {
		fmt.Println(err)
		return
	}
	s, err := c.Lookup(ctx, attrs)
	fmt.Println(string(s.Value), err)
}
