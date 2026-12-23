//go:build linux

package wl

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// idleDisplay is a Display on a socket whose peer never speaks, so Step blocks
// until something wakes it or its context ends.
func idleDisplay(t *testing.T) *Display {
	t.Helper()
	d, _ := idlePair(t)
	return d
}

// idlePair is an idleDisplay and the peer's end of its socket.
func idlePair(t *testing.T) (*Display, *net.UnixConn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cs [2]*net.UnixConn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "pair")
		nc, err := net.FileConn(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		cs[i] = nc.(*net.UnixConn)
	}
	t.Cleanup(func() { cs[1].Close() })
	d := &Display{conn: wayland.NewConn(cs[0]), windows: map[*wayland.Surface]*Window{}}
	t.Cleanup(func() { d.Close() })
	return d, cs[1]
}

// A wake that lands while the caller's timeout runs out is not an error, even
// when the timeout has expired by the time the woken Step finishes its work.
func TestStepWakeAndTimeoutTogether(t *testing.T) {
	d := idleDisplay(t)
	// The wake has to land before the deadline. A machine too busy for that
	// gets a later deadline and another go.
	for _, timeout := range []time.Duration{200 * time.Millisecond, 2 * time.Second, 10 * time.Second} {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		var woken atomic.Bool
		posted := make(chan struct{})
		go func() {
			defer close(posted)
			time.Sleep(30 * time.Millisecond)
			// Runs after the wake cancelled the wait, and outlasts the timeout.
			d.Post(func() {
				woken.Store(ctx.Err() == nil)
				<-ctx.Done()
			})
		}()
		err := d.Step(ctx)
		<-posted
		cancel()
		if woken.Load() {
			if err != nil {
				t.Fatalf("Step = %v, want nil", err)
			}
			return
		}
		// Take what is left of this go.
		d.Poll(context.Background())
	}
	t.Fatal("no wake landed before its deadline")
}

// A context the caller cancelled is still reported, wake or not.
func TestStepCallerCancel(t *testing.T) {
	d := idleDisplay(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if err := d.Step(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Step = %v, want context.Canceled", err)
	}
}

// A timeout alone still reports DeadlineExceeded (the backend forgives it).
func TestStepTimeout(t *testing.T) {
	d := idleDisplay(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := d.Step(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Step = %v, want DeadlineExceeded", err)
	}
}

// A wake neither gets lost to a Poll nor keeps a woken Step from reading what
// the compositor has already sent.
func TestWakeWithPollAndPendingEvents(t *testing.T) {
	d, peer := idlePair(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d.Wake()
	if err := d.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	done := false
	cb := d.conn.Display().Sync()
	cb.OnDone(func(uint32) { done = true })
	// wl_callback.done: object, size and opcode, data.
	msg := binary.NativeEndian.AppendUint32(nil, cb.ID())
	msg = binary.NativeEndian.AppendUint32(msg, 12<<16)
	msg = binary.NativeEndian.AppendUint32(msg, 0)
	if _, err := peer.Write(msg); err != nil {
		t.Fatal(err)
	}
	if err := d.Step(ctx); err != nil || !done {
		t.Fatalf("Step = %v, event delivered %v", err, done)
	}
}
