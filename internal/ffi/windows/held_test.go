//go:build windows

package windows

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testSetText, testCopyData = 0x000C, 0x004A // WM_SETTEXT, WM_COPYDATA

// copyData is COPYDATASTRUCT: a structure pointing at its bytes.
type copyData struct {
	//lint:ignore U1000 the system reads it
	kind uintptr
	size uint32
	data *byte
}

// reuse keeps what overwrote freed memory alive.
var reuse [][]byte

// TestMemoryHeldDuringCall passes a window procedure memory that nothing else
// refers to. A message sent within a thread hands the procedure the very
// address the caller passed, during the call. Before reading it the procedure
// does what may happen under any long call: another wrapper passes a pointer
// of its own, the collector runs, and new allocations take over freed memory.
// The result does not depend on timing.
func TestMemoryHeldDuringCall(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// A message that never returns should fail in seconds, with the stacks.
	stuck := time.AfterFunc(20*time.Second, func() { panic("a sent message did not return") })
	defer stuck.Stop()
	const size = 1024
	var received []byte
	proc := NewCallback(func(h uintptr, msg uint32, wp, lp uintptr) uintptr {
		if msg != testSetText && msg != testCopyData {
			return DefWindowProc(h, msg, wp, lp)
		}
		GetCursorPos()
		runtime.GC()
		runtime.GC()
		reuse = reuse[:0]
		for range 4096 {
			reuse = append(reuse, bytes.Repeat([]byte{'!'}, size))
		}
		if msg == testSetText {
			return DefWindowProc(h, msg, wp, lp) // copies the text from lp
		}
		c := Load[struct {
			kind uintptr
			size uint32
			data uintptr
		}](lp)
		received = bytes.Clone(OSBytes(c.data, int(c.size)))
		return 1
	})
	class := UTF16("ffi-held-during-call")
	if _, err := RegisterClassEx(&WndClassEx{WndProc: proc, Instance: ModuleHandle(), ClassName: &class[0]}); err != nil {
		t.Fatal(err)
	}
	defer UnregisterClass(&class[0], ModuleHandle())
	h, err := CreateWindowEx(0, &class[0], &class[0], 0, 0, 0, 0, 0, HWND_MESSAGE, 0, ModuleHandle())
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(h)

	// Both parts stay on this goroutine: a message to a window is served only
	// by the thread that made it.
	sendText(h, wideText(size/2))
	out := AllocOS(size)
	defer FreeOS(out)
	lazy(user32, "GetWindowTextW").Call(h, out, size/2)
	got, _ := ReadWString(out, size/2)
	if want := strings.Repeat("a", size/2-1); got != want {
		t.Errorf("string: the window took %.40q..., want %.40q...", got, want)
	}
	sendData(h, newCopyData(size))
	if want := bytes.Repeat([]byte{'a'}, size); !bytes.Equal(received, want) {
		t.Errorf("structure with a pointer: received %d bytes %.40q..., want %.40q...", len(received), received, want)
	}
}

//go:noinline
func wideText(n int) []uint16 {
	u := make([]uint16, n)
	for i := range n - 1 {
		u[i] = 'a'
	}
	return u
}

//go:noinline
func newCopyData(n int) *copyData {
	b := bytes.Repeat([]byte{'a'}, n)
	return &copyData{size: uint32(n), data: &b[0]}
}
