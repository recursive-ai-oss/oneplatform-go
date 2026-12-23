//go:build darwin && !ios && (amd64 || arm64)

package presence

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

type window struct {
	id, pid uintptr
	owner   string
}

// promptOwner reports whether a window's owner is one of the system's
// authentication agents.
func promptOwner(owner string) bool {
	for _, s := range []string{"coreauth", "LocalAuthentication", "SecurityAgent"} {
		if strings.Contains(owner, s) {
			return true
		}
	}
	return false
}

// windows lists the windows on screen by number and owning process; neither
// needs a permission, and no title is read.
func windows(t *testing.T) (out []window) {
	t.Helper()
	if err := ns.Load(); err != nil {
		t.Fatal(err)
	}
	ns.Pool(func() {
		// kCGWindowListOptionOnScreenOnly, kCGNullWindowID.
		list := ns.Func("CGWindowListCopyWindowInfo", []uintptr{1, 0})
		if list == 0 {
			t.Fatal("no window list")
		}
		defer ns.CFRelease(list)
		for i := range ns.Send(list, "count") {
			d := ns.Send(list, "objectAtIndex:", i)
			value := func(key string) ns.ID { return ns.Send(d, "objectForKey:", ns.Constant(key)) }
			owner, _ := ns.GoString(value("kCGWindowOwnerName"), 256)
			out = append(out, window{ns.Send(value("kCGWindowNumber"), "unsignedIntegerValue"),
				ns.Send(value("kCGWindowOwnerPID"), "unsignedIntegerValue"), owner})
		}
	})
	return out
}

// inUse returns why the prompt must not be shown now, or nil.
func inUse(t *testing.T) error {
	if ns.Symbol("CGDisplayIsAsleep") == 0 {
		return errors.New("cannot tell whether the display sleeps")
	}
	if ns.Func("CGDisplayIsAsleep", []uintptr{ns.Func("CGMainDisplayID", nil)})&0xffffffff != 0 {
		return errors.New("the display is asleep")
	}
	ioreg := func(args ...string) string {
		out, err := exec.Command("/usr/sbin/ioreg", args...).Output()
		if err != nil {
			t.Log("ioreg:", err)
			return ""
		}
		return string(out)
	}
	root := ioreg("-n", "Root", "-d1")
	// The idle time last: it is the answer that goes stale.
	return unattended(ioreg("-c", "IOHIDSystem"), root, 10*time.Minute)
}

// TestPrompt raises the real prompt for five seconds and takes it down through
// its context. It sends no input. It writes a picture of the prompt's window
// alone to ONEPLATFORM_PROMPT_PICTURE where screen capture is already allowed.
func TestPrompt(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PROMPT_TEST") == "" {
		t.Skip("set ONEPLATFORM_PROMPT_TEST=1 to show the system's prompt")
	}
	o := Options{DeviceCredential: true}
	if r, err := Can(context.Background(), o); r != Available || err != nil {
		t.Fatal("cannot prompt here:", r, err)
	}
	before := map[uintptr]bool{}
	for _, w := range windows(t) {
		before[w.id] = true
	}
	if err := inUse(t); err != nil {
		t.Skip("in use, nothing shown: ", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type answer struct {
		r   Result
		err error
	}
	done := make(chan answer, 1)
	start := time.Now()
	go func() {
		r, err := Confirm(ctx, "run an automatic OneApp test. This prompt closes by itself in a few seconds", o)
		done <- answer{r, err}
	}()
	var prompt window
	others := map[string]bool{}
	for prompt.id == 0 && time.Since(start) < 4*time.Second {
		time.Sleep(100 * time.Millisecond)
		for _, w := range windows(t) {
			switch {
			case before[w.id]:
			case promptOwner(w.owner):
				prompt = w
			default:
				others[w.owner] = true
			}
		}
	}
	if prompt.id == 0 {
		t.Error("no prompt window appeared; other new windows:", others)
	} else {
		t.Logf("prompt appeared after %v: window %d of %s (pid %d)", time.Since(start).Round(100*time.Millisecond), prompt.id, prompt.owner, prompt.pid)
		time.Sleep(500 * time.Millisecond) // let it finish drawing
		picture := os.Getenv("ONEPLATFORM_PROMPT_PICTURE")
		switch {
		case picture == "":
		case ns.Func("CGPreflightScreenCaptureAccess", nil)&0xff == 0:
			t.Log("no picture: screen capture is not allowed, and no permission is asked for")
		default:
			// -l one window, -o no shadow, -x no sound.
			cctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
			out, err := exec.CommandContext(cctx, "/usr/sbin/screencapture", "-x", "-o", "-l", strconv.FormatUint(uint64(prompt.id), 10), picture).CombinedOutput()
			stop()
			t.Logf("picture: error %v %s", err, out)
		}
	}
	select {
	case a := <-done:
		took := time.Since(start)
		t.Logf("Confirm returned %v, %v after %v", a.r, a.err, took.Round(100*time.Millisecond))
		if a.r != NotAvailable || !errors.Is(a.err, context.DeadlineExceeded) || took < 4900*time.Millisecond {
			t.Error("want the context's error when the context ends")
		}
	case <-time.After(15 * time.Second):
		// Ending the process is the other way the prompt goes.
		panic("Confirm did not return after its context ended")
	}
	if prompt.id == 0 {
		return
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		open := false
		for _, w := range windows(t) {
			open = open || w.id == prompt.id
		}
		if !open {
			t.Log("prompt closed")
			return
		}
		if time.Now().After(end) {
			t.Fatal("the prompt window is still on screen")
		}
	}
}

// TestNoPromptLeft reports authentication windows still on screen, from a
// process of its own: what remains after TestPrompt's process ended.
func TestNoPromptLeft(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PROMPT_CHECK") == "" {
		t.Skip("set ONEPLATFORM_PROMPT_CHECK=1 to look for a prompt left on screen")
	}
	for _, w := range windows(t) {
		if promptOwner(w.owner) {
			t.Errorf("window %d of %s (pid %d) is on screen", w.id, w.owner, w.pid)
		}
	}
}
