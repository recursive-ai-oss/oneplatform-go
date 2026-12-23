//go:build windows

package windows

import (
	"bytes"
	"runtime"
	"testing"
)

// Our data object read through the calls made on other programs' objects.
func TestDataObject(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !OleInitialize() {
		t.Fatal("OleInitialize")
	}
	d := NewDataObject([]uint16{CFHDrop, CF_UNICODETEXT}, map[uint16][]byte{CFHDrop: []byte("files"), CF_UNICODETEXT: []byte("t\x00\x00\x00")})
	if d == 0 {
		t.Fatal("no object")
	}
	if !d.Has(CFHDrop) || !d.Has(CF_UNICODETEXT) || d.Has(1234) {
		t.Fatal("formats")
	}
	// The block may be rounded up by the allocator.
	if b := d.Bytes(CFHDrop, 1024); !bytes.HasPrefix(b, []byte("files")) {
		t.Fatalf("%q", b)
	}
	if d.Bytes(1234, 1024) != nil || d.Bytes(CFHDrop, 2) != nil {
		t.Fatal("an absent or oversized block was returned")
	}
	Release(uintptr(d))
	if oleFind(uintptr(d)) != nil {
		t.Fatal("not released")
	}
}

type recorder struct {
	x, y         int32
	keys, effect uint32
	calls        []string
}

func (r *recorder) DragEnter(_ DataObject, keys uint32, x, y int32, effect uint32) uint32 {
	r.calls, r.keys, r.x, r.y, r.effect = append(r.calls, "enter"), keys, x, y, effect
	return DropEffectCopy
}

func (r *recorder) DragOver(uint32, int32, int32, uint32) uint32 {
	r.calls = append(r.calls, "over")
	return DropEffectMove
}

func (r *recorder) DragLeave() { r.calls = append(r.calls, "leave") }

func (r *recorder) Drop(DataObject, uint32, int32, int32, uint32) uint32 {
	r.calls = append(r.calls, "drop")
	return DropEffectLink
}

// The method table is called as OLE calls it.
func TestDropTargetTable(t *testing.T) {
	oleTables()
	r := &recorder{}
	obj := newOleObject(ole.targetVT, &iidDropTarget, r)
	if obj == 0 {
		t.Fatal("no object")
	}
	defer oleRelease(obj)
	effect := new(uint32)
	*effect = 7
	x, y := int32(-5), int32(70)
	pt := uintptr(uint32(x)) | uintptr(uint64(uint32(y))<<32)
	p := ref(effect)
	if hr := vtblInvoke(obj, 3, val(0), val(uintptr(MKLButton)), val(pt), p); hr != 0 || *effect != DropEffectCopy {
		t.Fatal(hr, *effect)
	}
	if r.x != -5 || r.y != 70 || r.keys != MKLButton || r.effect != 7 {
		t.Fatalf("%+v", r)
	}
	if hr := vtblInvoke(obj, 4, val(0), val(pt), p); hr != 0 || *effect != DropEffectMove {
		t.Fatal(hr, *effect)
	}
	VtblCall(obj, 5)
	if hr := vtblInvoke(obj, 6, val(0), val(0), val(pt), p); hr != 0 || *effect != DropEffectLink || len(r.calls) != 4 {
		t.Fatal(hr, *effect, r.calls)
	}
	other := new(uintptr)
	iid := iidDataObject
	if hr := vtblInvoke(obj, 0, ref(&iid), ref(other)); uint32(hr) != oleENoInterface || *other != 0 {
		t.Fatal("QueryInterface for another interface", hr)
	}
}
