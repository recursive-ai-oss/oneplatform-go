package oneplatform_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	op "recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func TestNewWindowSendsResize(t *testing.T) {
	a, err := op.New(op.WithBackend(op.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	w, err := a.NewWindow(op.WithSize(300, 200))
	if err != nil {
		t.Fatal(err)
	}
	var got []event.Resize
	for e, ok := a.Next(); ok; e, ok = a.Next() {
		if r, ok := e.(event.Resize); ok {
			got = append(got, r)
		}
	}
	want := []event.Resize{{Target: event.Target{Window: w.ID()}, Width: 300, Height: 200}}
	if !slices.Equal(got, want) {
		t.Fatalf("resizes %v, want %v", got, want)
	}
}

func TestPost(t *testing.T) {
	a, _ := headless(t)
	var order []int // only the app's goroutine touches it
	var wg sync.WaitGroup
	wg.Add(1)
	// The first function may run before the second is posted; it waits, so that
	// the one it posts is the third.
	second := make(chan struct{})
	go func() {
		defer wg.Done()
		a.Post(func() {
			order = append(order, 1)
			<-second
			a.Post(func() { order = append(order, 3); a.RequestQuit() })
		})
		a.Post(func() { order = append(order, 2) })
		close(second)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for e := range a.Events(ctx) {
		if _, ok := e.(event.QuitRequested); ok {
			break
		}
	}
	wg.Wait()
	if !slices.Equal(order, []int{1, 2, 3}) {
		t.Fatalf("ran %v", order)
	}
}

func TestPostAfterClose(t *testing.T) {
	a, _ := headless(t)
	if !a.Post(func() { t.Error("ran after Close") }) {
		t.Error("an open app refused a function")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if a.Post(func() { t.Error("ran after Close") }) {
		t.Error("a closed app took a function")
	}
	a.Wake()
	if err := a.Poll(); !errors.Is(err, op.ErrClosed) {
		t.Fatal(err)
	}
}

func TestWait(t *testing.T) {
	a, _ := headless(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := a.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	a.Wake()
	if err := a.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.Poll(); err != nil {
		t.Fatal(err)
	}
}
