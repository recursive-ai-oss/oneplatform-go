//go:build linux

package wl

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/wayland"
)

// idleDisplay is a Display on a socket whose peer never speaks, so Step blocks
// until something wakes it or its context ends.
func idleDisplay(t *testing.T) *Display {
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
	return d
}

// A wake that lands while the caller's timeout runs out is not an error, even
// when the timeout has expired by the time the woken Step finishes its work.
func TestStepWakeAndTimeoutTogether(t *testing.T) {
	d := idleDisplay(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	go func() {
		time.Sleep(30 * time.Millisecond)
		// Runs after the wake cancelled the wait, and outlasts the timeout.
		d.Post(func() { time.Sleep(300 * time.Millisecond) })
	}()
	if err := d.Step(ctx); err != nil {
		t.Fatalf("Step = %v, want nil", err)
	}
	if ctx.Err() == nil {
		t.Fatal("test setup: timeout had not expired")
	}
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
