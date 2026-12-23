package backend

import (
	"context"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/event"
)

// maxInbox bounds the events waiting for a program that stopped pumping.
const maxInbox = 8192

// Inbox hands events from a window system's own loop thread to the app's
// goroutine, which waits on it. Make one with NewInbox.
type Inbox struct {
	mu     sync.Mutex
	events []event.Event
	// news is signalled after an event is queued, wake by Wake.
	news, wake chan struct{}
}

// NewInbox returns an empty Inbox.
func NewInbox() *Inbox {
	return &Inbox{news: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
}

// Put queues an event, from any goroutine. When the queue is full, pointer
// motion goes first, then the oldest event.
func (q *Inbox) Put(e event.Event) {
	q.mu.Lock()
	if len(q.events) >= maxInbox {
		kept := q.events[:0]
		for _, o := range q.events {
			if _, ok := o.(event.PointerMove); !ok {
				kept = append(kept, o)
			}
		}
		q.events = kept
		if len(q.events) >= maxInbox {
			q.events = q.events[1:]
		}
	}
	q.events = append(q.events, e)
	q.mu.Unlock()
	select {
	case q.news <- struct{}{}:
	default:
	}
}

// Take removes and returns the queued events, oldest first.
func (q *Inbox) Take() []event.Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	events := q.events
	q.events = nil
	return events
}

func (q *Inbox) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.events)
}

// Wake makes the Wait in progress return, or the next one. It is safe from any
// goroutine.
func (q *Inbox) Wake() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Wait returns when an event is queued, Wake is called or timeout passes (0 is
// no limit). It returns ctx.Err() when ctx ends first and ErrClosed when done
// closes, and removes no events.
func (q *Inbox) Wait(ctx context.Context, timeout time.Duration, done <-chan struct{}) error {
	var expired <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		expired = t.C
	}
	for q.len() == 0 {
		select {
		case <-q.news:
			// It may be the signal of events already taken: look again.
		case <-q.wake:
			return nil
		case <-expired:
			return nil
		case <-done:
			return ErrClosed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
