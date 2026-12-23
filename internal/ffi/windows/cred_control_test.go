//go:build windows

package windows

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"testing"
	"unicode/utf16"
)

// TestCredentialStoreControls measures whether Windows returns what was just
// written while other credentials are being written, with and without each of
// the things that could explain a wrong answer: the collector, a second
// writer, and Go memory. It writes thousands of credentials, so it runs only
// with FFI_CONTROLS=1. Only the runs that take the package's lock may fail it.
func TestCredentialStoreControls(t *testing.T) {
	if os.Getenv("FFI_CONTROLS") == "" {
		t.Skip("set FFI_CONTROLS=1")
	}
	if child := os.Getenv("FFI_CHILD"); child != "" {
		w, _ := strconv.Atoi(child)
		store := goMemory
		if os.Getenv("FFI_LOCKED") != "" {
			store = locked
		}
		fmt.Println("child", w, "wrong:", writeAndRead(t, store, w))
		return
	}
	// Deleted again at the end, one at a time: a delete made beside another
	// write can be the one that is lost.
	t.Cleanup(func() {
		CredDelete("ffi-control-0")
		CredDelete("ffi-control-1")
	})
	for _, c := range []struct {
		name              string
		store             credStore
		writers           int
		collect, mustBeOK bool
	}{
		{"one writer, collector busy", goMemory, 1, true, false},
		{"two writers, collector off", goMemory, 2, false, false},
		{"two writers, system memory only", systemMemory, 2, true, false},
		{"two writers, Go memory, collector busy", goMemory, 2, true, false},
		{"two writers, locked", locked, 2, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			stop := make(chan struct{})
			var gc sync.WaitGroup
			if c.collect {
				gc.Add(1)
				go func() {
					defer gc.Done()
					for {
						select {
						case <-stop:
							return
						default:
							runtime.GC()
						}
					}
				}()
			} else {
				defer debug.SetGCPercent(debug.SetGCPercent(-1))
			}
			var wg sync.WaitGroup
			wrong := make([]int, c.writers)
			for w := range c.writers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					wrong[w] = writeAndRead(t, c.store, w)
				}()
			}
			wg.Wait()
			close(stop)
			gc.Wait()
			t.Logf("%s: wrong answers per writer of %d: %v", c.name, controlRounds, wrong)
			for _, n := range wrong {
				if c.mustBeOK && n != 0 {
					t.Errorf("%d wrong answers", n)
				}
			}
		})
	}
	for _, lock := range []string{"", "1"} {
		t.Run("two processes, locked="+strconv.FormatBool(lock != ""), func(t *testing.T) {
			var wg sync.WaitGroup
			for w := range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					cmd := exec.Command(os.Args[0], "-test.run=^TestCredentialStoreControls$", "-test.v")
					cmd.Env = append(os.Environ(), "FFI_CHILD="+strconv.Itoa(w), "FFI_LOCKED="+lock)
					out, err := cmd.CombinedOutput()
					t.Logf("%s", out)
					if err != nil || lock != "" && !bytes.Contains(out, []byte(fmt.Sprintf("child %d wrong: 0\n", w))) {
						t.Errorf("process %d: wrong answers or %v", w, err)
					}
				}()
			}
			wg.Wait()
		})
	}
}

const controlRounds = 1000

type credStore struct {
	write  func(target string, blob []byte) error
	read   func(target string) ([]byte, error)
	delete func(target string) error
}

var (
	goMemory = credStore{
		func(n string, b []byte) error { return credWrite(n, "probe", b) }, credRead, credDelete,
	}
	locked = credStore{
		func(n string, b []byte) error { return CredWrite(n, "probe", b) }, CredRead, CredDelete,
	}
	systemMemory = credStore{osCredWrite, osCredRead, credDelete}
)

// writeAndRead writes and reads back writer w's credential, counts the wrong
// answers and logs the first few.
func writeAndRead(t *testing.T, s credStore, w int) (wrong int) {
	name := fmt.Sprintf("ffi-control-%d", w)
	defer s.delete(name)
	for i := range controlRounds {
		err := s.write(name, credBlob(w, i))
		var got []byte
		if err == nil {
			got, err = s.read(name)
		}
		if err != nil || !bytes.Equal(got, credBlob(w, i)) {
			if wrong++; wrong <= 3 {
				t.Logf("writer %d, round %d: %s", w, i, describeRead(w, i, got, err))
			}
		}
	}
	return wrong
}

// osCredential is CREDENTIALW with every address a word.
type osCredential struct {
	Flags, Type uint32
	TargetName  uintptr
	Comment     uintptr
	LastWritten [2]uint32
	BlobSize    uint32
	Blob        uintptr
	Persist     uint32
	AttrCount   uint32
	Attributes  uintptr
	TargetAlias uintptr
	UserName    uintptr
}

func osString(s string) uintptr {
	u := append(utf16.Encode([]rune(s)), 0)
	p := AllocOS(2 * len(u))
	for i, c := range u {
		Store(p+uintptr(2*i), c)
	}
	return p
}

// osCredWrite and osCredRead hand the system no Go memory at all.
func osCredWrite(target string, blob []byte) error {
	name, data := osString(target), AllocOS(len(blob))
	c := AllocOS(128)
	defer FreeOS(name)
	defer FreeOS(data)
	defer FreeOS(c)
	copy(OSBytes(data, len(blob)), blob)
	Store(c, osCredential{Type: credTypeGeneric, TargetName: name, BlobSize: uint32(len(blob)), Blob: data, Persist: credPersistLocalMachine})
	if r, e := pCredWrite.Call(c, 0); r == 0 {
		return credError("CredWriteW", e)
	}
	return nil
}

func osCredRead(target string) ([]byte, error) {
	name, out := osString(target), AllocOS(8)
	defer FreeOS(name)
	defer FreeOS(out)
	if r, e := pCredRead.Call(name, credTypeGeneric, 0, out); r == 0 {
		return nil, credError("CredReadW", e)
	}
	p := Load[uintptr](out)
	defer pCredFree.Call(p)
	c := Load[osCredential](p)
	return bytes.Clone(OSBytes(c.Blob, int(c.BlobSize))), nil
}
