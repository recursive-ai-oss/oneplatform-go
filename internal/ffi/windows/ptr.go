package windows

import (
	"sync/atomic"
	"unsafe"
)

// sink forces every pointer handed to the system onto the heap, where the
// collector never moves it, whatever the caller's escape analysis would
// have decided. It is only an escape point: it is written with an atomic
// store, so concurrent callers never race, and it is not what keeps a
// pointee alive. Callers keep the pointee referenced until the call returns,
// so overwriting the slot from another goroutine cannot free anything in use.
var sink atomic.Pointer[byte]

// ptr returns p as the word the system receives; see sink. It is safe to
// call from any goroutine, and each call returns its own argument.
func ptr(p unsafe.Pointer) uintptr {
	sink.Store((*byte)(p))
	return uintptr(p)
}
