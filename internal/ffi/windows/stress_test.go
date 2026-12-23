//go:build windows

package windows

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCallsUnderCollection makes calls that pass strings, structures holding
// pointers and output buffers from several goroutines while the collector
// never rests. Run it with GODEBUG=clobberfree=1 too: freed memory is then
// overwritten, so a call reading memory that was not held gets wrong bytes.
// FFI_STRESS sets the length.
func TestCallsUnderCollection(t *testing.T) {
	length := 10 * time.Second
	if testing.Short() {
		length = time.Second
	}
	if d, err := time.ParseDuration(os.Getenv("FFI_STRESS")); err == nil {
		length = d
	}
	defer debug.SetGCPercent(debug.SetGCPercent(1))
	stop := make(chan struct{})
	var wg sync.WaitGroup
	// A check that fails stops itself only, so one run reports on all of them.
	var failures atomic.Int32

	// run repeats step until the time is up or the check fails. Each step
	// stays on one thread, as windows and COM objects require.
	run := func(name string, copies int, step func(worker, i int) error) *atomic.Int64 {
		var calls atomic.Int64
		var failed atomic.Bool
		for w := range copies {
			wg.Add(1)
			go func() {
				defer wg.Done()
				runtime.LockOSThread() // never unlocked: the thread ends with the goroutine
				CoInitialize(false)
				for i := 0; !failed.Load(); i++ {
					select {
					case <-stop:
						return
					default:
					}
					if err := step(w, i); err != nil {
						if !failed.Swap(true) {
							failures.Add(1)
						}
						t.Errorf("%s, iteration %d: %v", name, i, err)
						return
					}
					calls.Add(1)
				}
			}()
		}
		return &calls
	}
	// text is a fresh string each time, so its memory has no other owner.
	text := func(w, i, n int) string {
		return strings.Repeat(string(rune('A'+(w+i)%26)), n) + fmt.Sprint(w, "-", i)
	}

	counts := map[string]*atomic.Int64{}
	counts["strings"] = run("strings", 4, func(w, i int) error {
		s := text(w, i, 4000)
		if !compareOrdinal(UTF16(s), UTF16(s)) {
			return errors.New("the system read two equal strings as different")
		}
		return nil
	})

	var formats sync.Map // name -> the number the system gave it first
	counts["names"] = run("names", 2, func(w, i int) error {
		name := fmt.Sprintf("ffi-stress-%d-%s", i%32, strings.Repeat("n", 180))
		f := RegisterClipboardFormat(name)
		if first, _ := formats.LoadOrStore(name, f); first != f || f == 0 {
			return fmt.Errorf("format %d, first %d", f, first)
		}
		if got := ClipboardFormatName(f); got != name {
			return fmt.Errorf("name read back as %q", got)
		}
		return nil
	})

	// A credential is a structure of pointers to a name, a user and a blob.
	target := fmt.Sprintf("ffi-stress-%d", os.Getpid())
	if err := CredWrite(target, "probe", []byte{1}); errors.Is(err, ErrorNoSuchLogonSession) {
		t.Log("no credential set in this logon: credentials left out")
	} else if err != nil {
		t.Fatal(err)
	} else {
		defer func() {
			for w := range 2 {
				CredDelete(fmt.Sprint(target, "-", w))
			}
			CredDelete(target)
		}()
		counts["credentials"] = run("credentials", 2, func(w, i int) error {
			name := fmt.Sprint(target, "-", w)
			if err := CredWrite(name, text(w, i, 100), credBlob(w, i)); err != nil {
				return err
			}
			got, err := CredRead(name)
			if err == nil && bytes.Equal(got, credBlob(w, i)) {
				return nil
			}
			again, errAgain := CredRead(name)
			return fmt.Errorf("writer %d read %s; reading again gives %s", w, describeRead(w, i, got, err), describeRead(w, i, again, errAgain))
		})
	}

	// A window class is a structure pointing at its name; the windows are
	// message-only.
	proc := NewCallback(DefWindowProc)
	counts["classes"] = run("classes", 2, func(w, i int) error {
		name := text(w, i%40, 120)
		u := UTF16(name)
		if _, err := RegisterClassEx(&WndClassEx{WndProc: proc, Instance: ModuleHandle(), ClassName: &UTF16(name)[0]}); err != nil {
			return err
		}
		defer UnregisterClass(&u[0], ModuleHandle())
		h, err := CreateWindowEx(0, &UTF16(name)[0], &UTF16(text(w, i, 2000))[0], 0, 0, 0, 0, 0, HWND_MESSAGE, 0, ModuleHandle())
		if err != nil {
			return err
		}
		defer DestroyWindow(h)
		if got := ClassName(h); got != name {
			return fmt.Errorf("class name read back as %q", got)
		}
		if _, pid := WindowThreadProcess(h); pid != CurrentProcessID() {
			return fmt.Errorf("window of process %d", pid)
		}
		return nil
	})

	// Paths go in and come out through COM.
	dir := t.TempDir()
	counts["com"] = run("com", 2, func(w, i int) error {
		item, hr := ShellItemFromPath(dir)
		if hr.Failed() {
			return hr
		}
		if got, ok := ItemPath(item); !ok || !strings.EqualFold(got[strings.LastIndexByte(got, '\\'):], dir[strings.LastIndexByte(dir, '\\'):]) {
			return fmt.Errorf("path read back as %q, want %q", got, dir)
		}
		if i%50 != 0 {
			return nil
		}
		dlg, hr := CoCreateInstance(&CLSID_FileOpenDialog, &IID_IFileDialog)
		if hr.Failed() {
			return hr
		}
		defer Release(dlg)
		specs := []FilterSpec{{&UTF16(text(w, i, 50))[0], &UTF16("*.txt")[0]}}
		if hr := DialogSetFileTypes(dlg, specs); hr.Failed() {
			return hr
		}
		return nil
	})

	for end := time.Now().Add(length); time.Now().Before(end) && int(failures.Load()) < len(counts); {
		runtime.GC()
	}
	close(stop)
	wg.Wait()
	for name, n := range counts {
		t.Logf("%s: %d iterations", name, n.Load())
		if n.Load() == 0 && failures.Load() == 0 {
			t.Errorf("%s never ran", name)
		}
	}
}

// Enumerating must not consume a callback slot each time: a process has about
// 2000.
func TestEnumerationRepeats(t *testing.T) {
	for range 5000 {
		MonitorInfos()
		Monitors()
		EnumWindows(func(uintptr) bool { return false })
		EnumThreadWindows(CurrentThreadID(), func(uintptr) bool { return false })
	}
}

func BenchmarkPeekMessage(b *testing.B) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var m Msg
	b.ReportAllocs()
	for b.Loop() {
		PeekMessage(&m, true)
	}
}

func BenchmarkDispatchMessage(b *testing.B) {
	var m Msg // no window: nothing receives it
	b.ReportAllocs()
	for b.Loop() {
		DispatchMessage(&m)
	}
}

func BenchmarkGetCursorPos(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		GetCursorPos()
	}
}

// A call with words only, the baseline.
func BenchmarkGetKeyState(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		GetKeyState(0x10)
	}
}

// credBlob is what writer w stores the i'th time: its own name and number,
// over and over, so a wrong answer says where it came from.
func credBlob(w, i int) []byte {
	return bytes.Repeat(fmt.Appendf(nil, "w%02d-i%08d;", w, i), 80)
}

// describeRead names what a read returned to writer w after its i'th write.
func describeRead(w, i int, got []byte, err error) string {
	if err != nil {
		return "error " + err.Error()
	}
	var gw, gi int
	if _, err := fmt.Sscanf(string(got), "w%02d-i%08d;", &gw, &gi); err == nil && bytes.Equal(got, credBlob(gw, gi)) {
		switch {
		case gw != w:
			return fmt.Sprintf("writer %d's blob %d", gw, gi)
		case gi < i:
			return fmt.Sprintf("its own earlier blob %d, not %d", gi, i)
		case gi > i:
			return fmt.Sprintf("its own later blob %d, not %d", gi, i)
		}
		return "the right blob"
	}
	filler := len(got) > 0
	for _, c := range got {
		filler = filler && (c == 0xde || c == 0xad || c == 0xbe || c == 0xef)
	}
	if filler {
		return fmt.Sprintf("%d bytes of freed-memory filler", len(got))
	}
	return fmt.Sprintf("%d other bytes starting %x", len(got), got[:min(len(got), 32)])
}
