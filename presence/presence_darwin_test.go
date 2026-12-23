//go:build darwin && !ios && (amd64 || arm64)

package presence

import (
	"context"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Nothing here may raise the system's prompt: Can shows nothing, and the one
// evaluation runs on a context invalidated beforehand, which the system
// refuses without asking anybody.
func TestWithoutAPrompt(t *testing.T) {
	for _, o := range []Options{{}, {DeviceCredential: true}} {
		r, err := Can(context.Background(), o)
		if err != nil || r == Confirmed || r == Canceled || r == Failed {
			t.Fatal(r, err)
		}
		t.Logf("can %+v: %v", o, r)
	}
	c, err := newContext()
	if err != nil {
		t.Fatal(err)
	}
	defer ns.Release(c)
	// Both forbid a prompt: no interaction, and an evaluation after
	// invalidate fails at once.
	ns.Pool(func() {
		ns.Send(c, "setInteractionNotAllowed:", 1)
		ns.Send(c, "invalidate")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if r, err := evaluate(ctx, c, "test", Options{DeviceCredential: true}); r != NotAvailable || err != nil {
		t.Fatal(r, err)
	}
}

func TestResultOf(t *testing.T) {
	for code, want := range map[int]Result{-1: Failed, -2: Canceled, -4: Canceled, -5: NotEnrolled,
		-6: NotAvailable, -7: NotEnrolled, -8: LockedOut, -1004: NotAvailable} {
		if got := resultOf(code); got != want {
			t.Errorf("%d: %v, want %v", code, got, want)
		}
	}
}
