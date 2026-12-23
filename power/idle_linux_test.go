//go:build linux

package power

import (
	"context"
	"os"
	"testing"
	"time"
)

// Needs a display server with no input arriving: a private Xvfb, or a private
// compositor with ext-idle-notify-v1. Set ONEPLATFORM_IDLE_TEST=1 there.
func TestWindowSystemIdle(t *testing.T) {
	if os.Getenv("ONEPLATFORM_IDLE_TEST") != "1" {
		t.Skip("no private display server configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s := openIdle(ctx)
	if s == nil {
		t.Fatal("no idle source")
	}
	defer s.close()
	if away, err := s.idle(ctx, time.Hour); err != nil || away {
		t.Fatal("idle for an hour already", away, err)
	}
	for {
		away, err := s.idle(ctx, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if away {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}
