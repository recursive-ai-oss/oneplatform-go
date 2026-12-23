//go:build windows

package windows

import (
	"testing"
	"unsafe"
)

// CREDENTIALW is 80 bytes on 64-bit Windows and 52 on 32-bit.
func TestCredentialLayout(t *testing.T) {
	want := uintptr(52)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 80
	}
	if got := unsafe.Sizeof(credential{}); got != want {
		t.Fatalf("size %d, want %d", got, want)
	}
}
