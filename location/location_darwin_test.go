//go:build darwin && !ios && (amd64 || arm64)

package location

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Core Location's callbacks run on the main thread, which TestMain keeps.
var mainThread = make(chan func())

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainThread:
			f()
		case code := <-done:
			os.Exit(code)
		}
	}
}

func onMain(f func()) {
	done := make(chan struct{})
	mainThread <- func() { defer close(done); ns.Pool(f) }
	<-done
}

// The delegate is driven by hand with a made-up place: no manager is created
// and nothing asks for permission.
func TestDelegate(t *testing.T) {
	if err := setup(); err != nil {
		t.Fatal(err)
	}
	got := make(chan fix, 8)
	var delegate ns.ID
	var done func()
	onMain(func() {
		delegate, done = listen(func(p Position, err error) { got <- fix{p, err} })
		place := ns.SendF(ns.Send(ns.Class("CLLocation"), "alloc"), "initWithLatitude:longitude:", nil, 59.33, 18.07)
		ns.Send(delegate, "locationManager:didUpdateLocations:", 0, ns.Array(place))
		failure := func(code int) ns.ID {
			return ns.Send(ns.Class("NSError"), "errorWithDomain:code:userInfo:", ns.String("kCLErrorDomain"), uintptr(code), 0)
		}
		ns.Send(delegate, "locationManager:didFailWithError:", 0, failure(codeLocationUnknown))
		ns.Send(delegate, "locationManager:didFailWithError:", 0, failure(codeDenied))
	})
	defer done()
	next := func() fix {
		select {
		case f := <-got:
			return f
		case <-time.After(5 * time.Second):
			t.Fatal("nothing arrived")
			return fix{}
		}
	}
	f := next()
	if f.err != nil || f.p.Latitude != 59.33 || f.p.Longitude != 18.07 || f.p.Speed != nil || f.p.Time.IsZero() {
		t.Fatalf("%+v %v", f.p, f.err)
	}
	// The unknown position in between was passed over.
	if f := next(); !errors.Is(f.err, ErrPermissionDenied) {
		t.Fatal(f.err)
	}
}
