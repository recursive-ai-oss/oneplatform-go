package windows

import (
	"sync"
	"testing"
	"unsafe"
)

// TestPtrConcurrent checks that ptr returns the caller's own pointer when
// many goroutines call it at once (run with -race).
func TestPtrConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := new(int)
			*v = g
			for range 10000 {
				if got := ptr(unsafe.Pointer(v)); got != uintptr(unsafe.Pointer(v)) {
					t.Errorf("ptr returned another goroutine's pointer")
					return
				}
			}
		}()
	}
	wg.Wait()
}
