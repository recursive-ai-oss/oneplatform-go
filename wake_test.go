package oneplatform_test

import (
	"context"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
)

// Poll does not block, so it must not use up a Wake: the next Wait that would
// block returns at once.
func TestPollKeepsWake(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Wake()
	if err := app.Poll(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := app.Wait(ctx); err != nil {
		t.Fatalf("the wake was lost: %v", err)
	}
}
