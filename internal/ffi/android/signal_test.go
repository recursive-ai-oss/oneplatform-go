//go:build android && (amd64 || arm64)

package android

import (
	"runtime"
	"sync"
	"testing"
)

// Installing twice would chain the dispatcher to itself.
var installOnce = sync.OnceFunc(installSignals)

// The dispatcher leaves the process's first thread to the platform, as on a
// device, where the runtime never has it. Keep the main goroutine there so that
// the test runs on other threads.
func init() { runtime.LockOSThread() }

// With the dispatcher in front of the runtime's handlers, a fault in Go code is
// still a panic and preemption still stops a goroutine that never yields.
// This runs on any Linux machine: go test -tags android -buildmode=pie.
func TestSignalsReachTheRuntime(t *testing.T) {
	installOnce()
	wrapped := 0
	for _, h := range goHandlers {
		if h != 0 {
			wrapped++
		}
	}
	if wrapped != 6 {
		t.Fatalf("%d signals wrapped, want SIGILL, SIGTRAP, SIGBUS, SIGFPE, SIGSEGV and SIGURG", wrapped)
	}

	stop := false
	running := make(chan struct{})
	done := make(chan int)
	go func() {
		close(running)
		n := 0
		for !stop { // no calls: only an asynchronous preemption stops this loop
			n++
		}
		done <- n
	}()
	<-running
	runtime.GC() // stops the world
	stop = true
	<-done

	for range 100 {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("a nil dereference did not panic")
				}
			}()
			var p *[1]int
			p[0]++
		}()
	}
}
