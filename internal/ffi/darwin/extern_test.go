//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"context"
	"testing"
	"time"
)

func TestFloatsOffMainThread(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	Pool(func() {
		if IsMainThread() {
			t.Error("the test runs on the main thread")
		}
		n := SendF(Class("NSNumber"), "numberWithDouble:", nil, 2.5)
		if got := Float(n, "doubleValue"); got != 2.5 {
			t.Errorf("doubleValue = %v", got)
		}
		main := Func("CGMainDisplayID", nil)
		if r := FuncGetRect("CGDisplayBounds", []uintptr{main}); r.W <= 0 || r.H <= 0 {
			t.Errorf("display bounds %v", r)
		}
	})
}

func TestBlockOnMainThread(t *testing.T) {
	var seen []uintptr
	onMain(func() {
		if err := Load(); err != nil {
			t.Error(err)
			return
		}
		block, err := NewBlock(func(c *Call) { seen = append(seen, c.Arg(1)) })
		if err != nil {
			t.Error(err)
			return
		}
		Pool(func() {
			// The block takes (object, index, stop).
			Send(Array(String("a"), String("b"), String("c")), "enumerateObjectsUsingBlock:", block)
		})
	})
	if len(seen) != 3 || seen[0] != 0 || seen[2] != 2 {
		t.Errorf("indexes %v", seen)
	}
}

// A capture block keeps what a call on a thread without Go's state hands it.
func TestCapture(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	Pool(func() {
		c, err := NewCapture(true)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, ok := c.Poll(); ok {
			t.Fatal("done before the call")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		if _, _, err := c.Wait(ctx, nil); err != context.DeadlineExceeded {
			t.Errorf("Wait = %v", err)
		}
		s := String("kept beyond its pool")
		CallBlock(c.Block(), 1, s)
		flag, obj, ok := c.Poll()
		if !ok || flag != 1 || obj != s {
			t.Errorf("Poll = %v %v %v", flag, obj, ok)
		}
		Release(obj)
	})
}

// A handler with one parameter is called with anything at all in the second
// register, which must be neither retained nor handed on.
func TestErrorCapture(t *testing.T) {
	if err := Load(); err != nil {
		t.Fatal(err)
	}
	Pool(func() {
		c, err := NewErrorCapture()
		if err != nil {
			t.Fatal(err)
		}
		s := String("a failure")
		CallBlock(c.Block(), s, 1)
		if a, b, ok := c.Poll(); !ok || a != s || b != 0 {
			t.Errorf("Poll = %v %v %v", a, b, ok)
		}
		Release(s)
	})
}
