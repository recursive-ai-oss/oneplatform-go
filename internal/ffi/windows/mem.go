//go:build windows

package windows

// Memory the system owns. Nothing here refers to Go memory: what the system
// keeps after a call returns (object blocks, method tables, BSTRs, clipboard
// blocks) is allocated by the system and filled through these functions.

import "unsafe"

// ptrAt turns an address the system returned into a pointer without the
// uintptr-to-Pointer conversion go vet rejects; the memory is not Go's.
func ptrAt(addr uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&addr)) }

// maxOSBlock bounds any block read back from system memory (256 MiB).
const maxOSBlock = 256 << 20

// OSBytes views n bytes of system-owned memory at addr. The caller must not
// use the slice after the memory is released. n is bounded by maxOSBlock.
func OSBytes(addr uintptr, n int) []byte {
	if addr == 0 || n <= 0 || n > maxOSBlock {
		return nil
	}
	return unsafe.Slice((*byte)(ptrAt(addr)), n)
}

// Load copies a T out of system-owned memory at addr, the zero value for
// address 0.
func Load[T any](addr uintptr) (v T) {
	if addr == 0 {
		return v
	}
	return *(*T)(ptrAt(addr))
}

// Store writes v to system-owned memory at addr, to answer a message that
// asks the window procedure to fill a structure; address 0 is ignored. T must
// hold no pointers, and Store panics if it does.
func Store[T any](addr uintptr, v T) {
	mustBeFlat[T]()
	if addr == 0 {
		return
	}
	*(*T)(ptrAt(addr)) = v
}
