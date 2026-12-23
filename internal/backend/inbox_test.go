package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
)

// Waiting after the events were taken waits for the next one: the signal left
// behind by those taken is not news.
func TestInboxWaitAfterTake(t *testing.T) {
	q := NewInbox()
	q.Put(event.QuitRequested{})
	if got := len(q.Take()); got != 1 {
		t.Fatalf("took %d", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := q.Wait(ctx, 0, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v with nothing queued", err)
	}
}

func TestInboxWaitEnds(t *testing.T) {
	q := NewInbox()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go q.Put(event.QuitRequested{})
	if err := q.Wait(ctx, 0, nil); err != nil || len(q.Take()) != 1 {
		t.Fatal("an event did not end the wait", err)
	}
	q.Wake()
	if err := q.Wait(ctx, 0, nil); err != nil {
		t.Fatal("a wake made before the wait", err)
	}
	if err := q.Wait(ctx, time.Millisecond, nil); err != nil {
		t.Fatal("timeout", err)
	}
	done := make(chan struct{})
	close(done)
	if err := q.Wait(ctx, 0, done); !errors.Is(err, ErrClosed) {
		t.Fatal("closed", err)
	}
}
