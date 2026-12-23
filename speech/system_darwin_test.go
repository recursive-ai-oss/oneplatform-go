//go:build darwin && !ios

package speech_test

import (
	"os"
	"runtime"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

func init() { runtime.LockOSThread() }

// The delegate is called on the main thread: the tests run beside its run
// loop.
func TestMain(m *testing.M) {
	if ns.Load() != nil {
		os.Exit(m.Run())
	}
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case code := <-done:
			os.Exit(code)
		default:
		}
		ns.Pool(func() {
			loop := ns.Send(ns.Class("NSRunLoop"), "currentRunLoop")
			until := ns.SendF(ns.Class("NSDate"), "dateWithTimeIntervalSinceNow:", nil, 0.01)
			ns.Send(loop, "runMode:beforeDate:", ns.Constant("NSDefaultRunLoopMode"), until)
		})
		time.Sleep(time.Millisecond)
	}
}
