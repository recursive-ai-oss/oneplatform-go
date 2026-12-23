//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

// AppKit calls must come from the first thread, and tests run on others, so
// TestMain keeps the main goroutine there and runs submitted functions.
var mainThread = make(chan func())

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	if err := Load(); err != nil {
		panic(err)
	}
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
	mainThread <- func() { defer close(done); Pool(f) }
	<-done
}

// An unset address is reported in words; jumping to it would end the process.
func TestCallOfNothingPanics(t *testing.T) {
	for name, call := range map[string]func(){
		"plain":  func() { plain(0, nil) },
		"invoke": func() { invoke(0, nil, nil) },
	} {
		func() {
			defer func() {
				if s, _ := recover().(string); !strings.HasPrefix(s, "darwin: call of a function") {
					t.Errorf("%s: recovered %q", name, s)
				}
			}()
			call()
		}()
	}
}

func TestCalls(t *testing.T) {
	onMain(func() {
		if !IsMainThread() {
			t.Error("not on the main thread")
		}
		for _, s := range []string{"", "plain", "Zoë 日本語 😀", "nul\x00inside", strings.Repeat("x", 1<<20)} {
			got, err := GoString(String(s), 2<<20)
			if err != nil || got != s {
				t.Errorf("string of %d bytes came back as %d bytes, %v", len(s), len(got), err)
			}
		}
		if _, err := GoString(String("four"), 3); err != ErrTooLarge {
			t.Errorf("limit: %v", err)
		}
		if b, err := GoBytes(Data([]byte{1, 0, 2}), 3); err != nil || string(b) != "\x01\x00\x02" {
			t.Errorf("data: %v %v", b, err)
		}
		if n := Send(Array(String("a"), String("b")), "count"); n != 2 {
			t.Errorf("array count %d", n)
		}
		num := SendF(Class("NSNumber"), "numberWithDouble:", nil, 2.5)
		if v := Float(num, "doubleValue"); v != 2.5 {
			t.Errorf("double %v", v)
		}
		// A structure of two doubles travels in floating-point registers both ways.
		pt := SendF(Class("NSValue"), "valueWithPoint:", nil, 3.25, -7)
		if got := GetPoint(pt, "pointValue"); got != (Point{3.25, -7}) {
			t.Errorf("point %v", got)
		}
		r := Rect{1.5, 2, 300, 4000}
		val := Class("NSValue")
		if got := GetRect(SendRect(val, "valueWithRect:", r), "rectValue"); got != r {
			t.Errorf("rect %v", got)
		}
	})
}

// deep grows the goroutine stack, which moves it, while C frames wait.
func deep(n int) int {
	var pad [512]byte
	pad[n%len(pad)] = 1
	if n == 0 {
		return int(pad[0])
	}
	return deep(n-1) + int(pad[n%len(pad)])
}

// calls counts handler runs; the test class is registered once per process.
var calls int

func TestCallbacks(t *testing.T) {
	start := calls
	onMain(func() {
		var obj ID
		cls, err := NewClass("OPTestObject", "NSObject", nil, []Method{
			{Sel: "isEqual:", Types: "B@:@", Do: func(c *Call) {
				calls++
				deep(2000)
				runtime.GC()
				c.ReturnBool(c.Int(0) == 42)
			}},
			// A method that calls itself through AppKit, nesting C and Go.
			{Sel: "nest:", Types: "Q@:Q", Do: func(c *Call) {
				n := c.Int(0)
				if n == 0 {
					c.Return(1000)
					return
				}
				v := Send(c.Self, "nest:", n-1)
				deep(200)
				c.Return(v + n)
			}},
			{Sel: "frame", Types: "{CGRect={CGPoint=dd}{CGSize=dd}}@:", Do: func(c *Call) { c.ReturnRect(Rect{1, 2, 3, 4}) }},
			{Sel: "range", Types: "{_NSRange=QQ}@:", Do: func(c *Call) { c.ReturnRange(Range{5, 6}) }},
			{Sel: "setRect:", Types: "v@:{CGRect={CGPoint=dd}{CGSize=dd}}", Do: func(c *Call) {
				if r := c.Rect(); r != (Rect{9, 8, 7, 6}) {
					t.Error("rectangle parameter", r)
				}
				calls++
			}},
			{Sel: "silent", Types: "Q@:", Do: func(*Call) { calls++ }},
			// The shape of -setMarkedText:selectedRange:replacementRange:, whose
			// second range does not fit the x86-64 argument registers.
			{Sel: "a:b:c:", Types: "v@:@{_NSRange=QQ}{_NSRange=QQ}", Do: func(c *Call) {
				if c.Int(0) != 1 || c.RangeArg(1) != (Range{2, 3}) || c.RangeArg(3) != (Range{4, 5}) {
					t.Error("spilled parameters", c.Int(0), c.RangeArg(1), c.RangeArg(3))
				}
				calls++
			}},
		})
		if err != nil {
			t.Error(err)
			return
		}
		obj = Send(Send(cls, "alloc"), "init")
		defer Release(obj)
		if !Bool(obj, "isEqual:", 42) || Bool(obj, "isEqual:", 7) {
			t.Error("isEqual: results")
		}
		if v := Send(obj, "nest:", 20); v != 1000+20*21/2 {
			t.Errorf("nest: %d", v)
		}
		if r := GetRect(obj, "frame"); r != (Rect{1, 2, 3, 4}) {
			t.Errorf("frame %v", r)
		}
		if r := GetRange(obj, "range"); r != (Range{5, 6}) {
			t.Errorf("range %v", r)
		}
		SendRect(obj, "setRect:", Rect{9, 8, 7, 6})
		args := []uintptr{1, 2, 3, 4, 5}
		if runtime.GOARCH == "amd64" {
			args = []uintptr{1, 2, 3, 0, 4, 5} // the second range starts on the stack
		}
		Send(obj, "a:b:c:", args...)
		if v := Send(obj, "silent"); v != 0 {
			t.Errorf("a handler that returns nothing answered %d", v)
		}
		// Foundation calls back through its own frames.
		before := calls
		Send(Array(obj, obj, obj), "makeObjectsPerformSelector:", Sel("silent"))
		if calls != before+3 {
			t.Errorf("makeObjectsPerformSelector: ran %d handlers", calls-before)
		}
		// From another thread our methods answer zero and run nothing.
		before = calls
		Send(obj, "performSelectorInBackground:withObject:", Sel("silent"), 0)
		SendF(Class("NSThread"), "sleepForTimeInterval:", nil, 0.2)
		if calls != before {
			t.Error("a handler ran off the main thread")
		}
	})
	if calls-start < 4 {
		t.Errorf("%d calls", calls-start)
	}
}

func TestEnvironmentAndImage(t *testing.T) {
	if err := Setenv("OP_TEST_VAR", "värde"); err != nil {
		t.Fatal(err)
	}
	if v, ok := Getenv("OP_TEST_VAR"); !ok || v != "värde" {
		t.Errorf("getenv %q %v", v, ok)
	}
	if Setenv("A=B", "") == nil || Setenv("A", "x\x00y") == nil {
		t.Error("invalid variables accepted")
	}
	onMain(func() {
		px := make([]byte, 4*3*2)
		img, err := NewImage(px, 3, 2, 12, false)
		if err != nil {
			t.Error(err)
			return
		}
		if w := Func("CGImageGetWidth", []uintptr{img}); w != 3 {
			t.Errorf("width %d", w)
		}
		CFRelease(img)
		for _, bad := range [][3]int{{0, 2, 12}, {3, 3, 12}, {3, 2, 8}, {1 << 30, 1, 1 << 30}} {
			if _, err := NewImage(px, bad[0], bad[1], bad[2], false); err == nil {
				t.Errorf("image %v accepted", bad)
			}
		}
	})
}
