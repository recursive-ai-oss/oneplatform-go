//go:build windows

package windows

import (
	"testing"
	"unsafe"
)

func TestVariantLayout(t *testing.T) {
	if got := unsafe.Sizeof(Variant{}); got != 24 {
		t.Fatalf("VARIANT is %d bytes, want 24", got)
	}
}

func TestBSTRRoundTrip(t *testing.T) {
	b := NewBSTR("héllo ✓")
	if b == 0 {
		t.Fatal("no BSTR")
	}
	defer FreeBSTR(b)
	// A BSTR keeps its byte length in the four bytes before the characters.
	if n := Load[uint32](b - 4); n != 2*uint32(len([]rune("héllo ✓"))) {
		t.Fatalf("byte length %d", n)
	}
	s, ok := ReadWString(b, 100)
	if !ok || s != "héllo ✓" {
		t.Fatalf("read back %q %v", s, ok)
	}
}

func TestReadWStringBound(t *testing.T) {
	blk := AllocOS(64)
	defer FreeOS(blk)
	for i := 0; i < 32; i++ {
		Store(blk+uintptr(i)*2, uint16('a'))
	}
	if _, ok := ReadWString(blk, 8); ok {
		t.Fatal("an unterminated string longer than the bound must be refused")
	}
	Store(blk+10, uint16(0))
	if s, ok := ReadWString(blk, 8); !ok || s != "aaaaa" {
		t.Fatalf("got %q %v", s, ok)
	}
}

func TestSafeArray(t *testing.T) {
	if NewSafeArrayI4(nil) != 0 || NewSafeArrayI4(make([]int32, 2000)) != 0 {
		t.Fatal("empty and oversized arrays are refused")
	}
	if NewSafeArrayI4([]int32{3, 1, 2}) == 0 {
		t.Fatal("no SAFEARRAY")
	}
}

func TestClientGeometryOfNoWindow(t *testing.T) {
	if _, ok := ClientGeometry(0); ok {
		t.Fatal("no window has no geometry")
	}
}

func FuzzReadWString(f *testing.F) {
	f.Add([]byte("a\x00b\x00\x00\x00"), 8)
	f.Add([]byte{0xff, 0xd8, 0x00, 0xdc, 0, 0}, 4)
	f.Fuzz(func(t *testing.T, data []byte, max int) {
		if len(data) > 4096 || len(data) < 2 {
			return
		}
		blk := AllocOS(len(data) + 2)
		defer FreeOS(blk)
		for i, b := range data {
			Store(blk+uintptr(i), b)
		}
		// Whatever the bytes, the read stays inside the bound and the block.
		if max < 1 || max > len(data)/2 {
			max = len(data) / 2
		}
		ReadWString(blk, max)
	})
}
