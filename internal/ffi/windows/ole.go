//go:build windows

package windows

// OLE drag and drop
// (https://learn.microsoft.com/windows/win32/com/drag-and-drop): the
// IDropTarget, IDropSource and IDataObject this library implements, and the
// calls on another program's IDataObject. Every object the system holds is
// system memory: two words, the method table and a key to the Go value.

import (
	"sync"
	"syscall"
)

var (
	pOleInitialize         = lazy(ole32, "OleInitialize")
	pRegisterDragDrop      = lazy(ole32, "RegisterDragDrop")
	pRevokeDragDrop        = lazy(ole32, "RevokeDragDrop")
	pDoDragDrop            = lazy(ole32, "DoDragDrop")
	pReleaseStgMedium      = lazy(ole32, "ReleaseStgMedium")
	pSHCreateStdEnumFmtEtc = lazy(shell32, "SHCreateStdEnumFmtEtc")
)

// Drop effects (oleidl.h).
const (
	DropEffectNone uint32 = 0
	DropEffectCopy uint32 = 1
	DropEffectMove uint32 = 2
	DropEffectLink uint32 = 4
)

// Key state bits of the drag callbacks.
const (
	MKLButton uint32 = 0x0001
	MKRButton uint32 = 0x0002
	MKShift   uint32 = 0x0004
	MKControl uint32 = 0x0008
	MKMButton uint32 = 0x0010
)

// Standard clipboard formats used by drags (winuser.h).
const CFHDrop uint16 = 15

const (
	oleSOK           = 0
	oleSFalse        = 1
	oleENoInterface  = 0x80004002
	oleEPointer      = 0x80004003
	oleENotImpl      = 0x80004001
	oleEOutOfMemory  = 0x8007000E
	dvEFormatEtc     = 0x80040064
	oleENotSupported = 0x80040003 // OLE_E_ADVISENOTSUPPORTED

	dragDropSDrop              = 0x00040100
	dragDropSCancel            = 0x00040101
	dragDropSUseDefaultCursors = 0x00040102

	tymedHGlobal    = 1
	dvaspectContent = 1
)

var (
	iidDropSource = GUID{Data1: 0x00000121, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidDropTarget = GUID{Data1: 0x00000122, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidDataObject = GUID{Data1: 0x0000010E, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidOleUnknown = GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// formatEtc is FORMATETC and stgMedium STGMEDIUM (objidl.h), 64-bit layout.
type formatEtc struct {
	Format uint16
	_      [3]uint16
	Device uintptr
	Aspect uint32
	Index  int32
	Tymed  uint32
	_      uint32
}

type stgMedium struct {
	Tymed   uint32
	_       uint32
	Handle  uintptr
	Release uintptr
}

// OleInitialize enters the calling thread into the single-threaded apartment
// drag and drop needs; it fails on a thread already in the multithreaded one.
func OleInitialize() bool {
	r, _ := pOleInitialize.Call(0)
	return HRESULT(int32(r)) >= 0
}

// The objects the system holds.
var ole struct {
	sync.Mutex
	objs map[uintptr]*oleObject
	next uintptr

	once                             sync.Once
	targetVT, sourceVT, dataObjectVT uintptr
}

type oleObject struct {
	iid  *GUID
	refs int32
	impl any
	mem  uintptr
}

func newOleObject(vt uintptr, iid *GUID, impl any) uintptr {
	mem := AllocOS(16)
	if mem == 0 || vt == 0 {
		FreeOS(mem)
		return 0
	}
	ole.Lock()
	defer ole.Unlock()
	if ole.objs == nil {
		ole.objs = map[uintptr]*oleObject{}
	}
	ole.next++
	ole.objs[ole.next] = &oleObject{iid: iid, refs: 1, impl: impl, mem: mem}
	Store(mem, vt)
	Store(mem+8, ole.next)
	return mem
}

func oleFind(this uintptr) *oleObject {
	if this == 0 {
		return nil
	}
	key := Load[uintptr](this + 8)
	ole.Lock()
	defer ole.Unlock()
	return ole.objs[key]
}

func oleQueryInterface(this, riid, out uintptr) uintptr {
	if out == 0 || riid == 0 {
		return oleEPointer
	}
	o := oleFind(this)
	id := Load[GUID](riid)
	if o == nil || id != iidOleUnknown && id != *o.iid {
		Store(out, uintptr(0))
		return oleENoInterface
	}
	oleAddRef(this)
	Store(out, this)
	return oleSOK
}

func oleAddRef(this uintptr) uintptr {
	o := oleFind(this)
	if o == nil {
		return 0
	}
	ole.Lock()
	defer ole.Unlock()
	o.refs++
	return uintptr(o.refs)
}

func oleRelease(this uintptr) uintptr {
	o := oleFind(this)
	if o == nil {
		return 0
	}
	ole.Lock()
	defer ole.Unlock()
	o.refs--
	if o.refs > 0 {
		return uintptr(o.refs)
	}
	delete(ole.objs, Load[uintptr](this+8))
	FreeOS(o.mem)
	return 0
}

func oleTables() {
	ole.once.Do(func() {
		qi := syscall.NewCallback(oleQueryInterface)
		add := syscall.NewCallback(oleAddRef)
		rel := syscall.NewCallback(oleRelease)
		ole.targetVT = NewVtable(qi, add, rel,
			syscall.NewCallback(targetEnter), syscall.NewCallback(targetOver),
			syscall.NewCallback(targetLeave), syscall.NewCallback(targetDrop))
		ole.sourceVT = NewVtable(qi, add, rel,
			syscall.NewCallback(sourceContinue), syscall.NewCallback(sourceFeedback))
		notImpl := func(n int) uintptr {
			switch n {
			case 2:
				return syscall.NewCallback(func(_, _ uintptr) uintptr { return oleENotSupported })
			case 3:
				return syscall.NewCallback(func(_, _, _ uintptr) uintptr { return oleENotImpl })
			case 4:
				return syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return oleENotImpl })
			}
			return syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return oleENotSupported })
		}
		ole.dataObjectVT = NewVtable(qi, add, rel,
			syscall.NewCallback(dataGet),
			notImpl(3), // GetDataHere
			syscall.NewCallback(dataQuery),
			notImpl(3), // GetCanonicalFormatEtc
			notImpl(4), // SetData
			syscall.NewCallback(dataEnum),
			notImpl(5), // DAdvise
			notImpl(2), // DUnadvise
			notImpl(2), // EnumDAdvise
		)
	})
}

// ---- the target ----

// DropHandler receives what is dragged over a window, on the window's thread.
// x and y are screen pixels, keys the MK bits, effect the source's allowed
// effects; the result is the effect the drop would have. data is valid only
// during the call.
type DropHandler interface {
	DragEnter(data DataObject, keys uint32, x, y int32, effect uint32) uint32
	DragOver(keys uint32, x, y int32, effect uint32) uint32
	DragLeave()
	Drop(data DataObject, keys uint32, x, y int32, effect uint32) uint32
}

// RegisterDropTarget makes hwnd take drags. The thread must have called
// OleInitialize. revoke undoes it.
func RegisterDropTarget(hwnd uintptr, h DropHandler) (revoke func(), ok bool) {
	oleTables()
	obj := newOleObject(ole.targetVT, &iidDropTarget, h)
	if obj == 0 {
		return nil, false
	}
	r, _ := pRegisterDragDrop.Call(hwnd, obj)
	oleRelease(obj) // the registration holds its own reference
	if HRESULT(int32(r)).Failed() {
		return nil, false
	}
	return func() { pRevokeDragDrop.Call(hwnd) }, true
}

func handlerOf(this uintptr) DropHandler {
	if o := oleFind(this); o != nil {
		h, _ := o.impl.(DropHandler)
		return h
	}
	return nil
}

// point unpacks a POINTL passed by value in one register.
func point(pt uintptr) (x, y int32) { return int32(uint32(pt)), int32(uint32(uint64(pt) >> 32)) }

func targetEnter(this, data, keys, pt, effect uintptr) uintptr {
	h := handlerOf(this)
	if h == nil || effect == 0 {
		return oleEPointer
	}
	x, y := point(pt)
	Store(effect, h.DragEnter(DataObject(data), uint32(keys), x, y, Load[uint32](effect)))
	return oleSOK
}

func targetOver(this, keys, pt, effect uintptr) uintptr {
	h := handlerOf(this)
	if h == nil || effect == 0 {
		return oleEPointer
	}
	x, y := point(pt)
	Store(effect, h.DragOver(uint32(keys), x, y, Load[uint32](effect)))
	return oleSOK
}

func targetLeave(this uintptr) uintptr {
	if h := handlerOf(this); h != nil {
		h.DragLeave()
	}
	return oleSOK
}

func targetDrop(this, data, keys, pt, effect uintptr) uintptr {
	h := handlerOf(this)
	if h == nil || effect == 0 {
		return oleEPointer
	}
	x, y := point(pt)
	Store(effect, h.Drop(DataObject(data), uint32(keys), x, y, Load[uint32](effect)))
	return oleSOK
}

// DataObject is another program's IDataObject.
type DataObject uintptr

func globalFormat(format uint16) *formatEtc {
	return &formatEtc{Format: format, Aspect: dvaspectContent, Index: -1, Tymed: tymedHGlobal}
}

// Has reports whether the data is offered in a format as a memory block.
func (d DataObject) Has(format uint16) bool {
	fe := globalFormat(format)
	return vtblInvoke(uintptr(d), 5, ref(fe)) == oleSOK
}

// Bytes copies the block of a format, or nil when it is absent or larger than
// max. The block is the source's: it is locked for the copy and released.
func (d DataObject) Bytes(format uint16, max int) []byte {
	fe := globalFormat(format)
	m := new(stgMedium)
	if vtblInvoke(uintptr(d), 3, ref(fe), ref(m)) != oleSOK {
		return nil
	}
	defer pReleaseStgMedium.invoke(ref(m))
	if m.Tymed != tymedHGlobal || m.Handle == 0 {
		return nil
	}
	size, _ := pGlobalSize.Call(m.Handle)
	if size == 0 || size > uintptr(max) {
		return nil
	}
	p, _ := pGlobalLock.Call(m.Handle)
	if p == 0 {
		return nil
	}
	defer pGlobalUnlock.Call(m.Handle)
	return append([]byte(nil), OSBytes(p, int(size))...)
}

// ---- the source ----

// dataItems is what a data object of ours offers.
type dataItems struct {
	formats []uint16 // in the order offered
	data    map[uint16][]byte
}

// NewDataObject returns an IDataObject over the blocks, offered in the order
// of formats. The caller releases it with [Release].
func NewDataObject(formats []uint16, data map[uint16][]byte) DataObject {
	oleTables()
	return DataObject(newOleObject(ole.dataObjectVT, &iidDataObject, &dataItems{formats, data}))
}

func (items *dataItems) find(fe uintptr) ([]byte, bool) {
	f := Load[formatEtc](fe)
	b, ok := items.data[f.Format]
	return b, ok && f.Tymed&tymedHGlobal != 0 && f.Aspect == dvaspectContent
}

func itemsOf(this uintptr) *dataItems {
	if o := oleFind(this); o != nil {
		i, _ := o.impl.(*dataItems)
		return i
	}
	return nil
}

func dataGet(this, fe, medium uintptr) uintptr {
	items := itemsOf(this)
	if items == nil || fe == 0 || medium == 0 {
		return oleEPointer
	}
	b, ok := items.find(fe)
	if !ok {
		return dvEFormatEtc
	}
	h, _ := pGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(max(len(b), 1)))
	if h == 0 {
		return oleEOutOfMemory
	}
	p, _ := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return oleEOutOfMemory
	}
	copy(OSBytes(p, len(b)), b)
	pGlobalUnlock.Call(h)
	// With no release object the receiver frees the block.
	Store(medium, stgMedium{Tymed: tymedHGlobal, Handle: h})
	return oleSOK
}

func dataQuery(this, fe uintptr) uintptr {
	items := itemsOf(this)
	if items == nil || fe == 0 {
		return oleEPointer
	}
	if _, ok := items.find(fe); ok {
		return oleSOK
	}
	return dvEFormatEtc
}

func dataEnum(this, direction, out uintptr) uintptr {
	items := itemsOf(this)
	if items == nil || out == 0 {
		return oleEPointer
	}
	Store(out, uintptr(0))
	if direction != 1 || len(items.formats) == 0 { // DATADIR_GET
		return oleENotImpl
	}
	list := make([]formatEtc, len(items.formats))
	for i, f := range items.formats {
		list[i] = *globalFormat(f)
	}
	r, _ := pSHCreateStdEnumFmtEtc.invoke(val(uintptr(len(list))), elems(list), val(out))
	return r
}

// dragSource asks the program whether the drag goes on.
type dragSource struct {
	next func(escape bool, keys uint32) DragStep
}

// DragStep is what a drag does next.
type DragStep uint8

// The steps of a drag.
const (
	DragContinue DragStep = iota
	DragDrop
	DragCancel
)

func sourceContinue(this, escape, keys uintptr) uintptr {
	o := oleFind(this)
	if o == nil {
		return dragDropSCancel
	}
	s, ok := o.impl.(*dragSource)
	if !ok {
		return dragDropSCancel
	}
	switch s.next(int32(escape) != 0, uint32(keys)) {
	case DragDrop:
		return dragDropSDrop
	case DragCancel:
		return dragDropSCancel
	}
	return oleSOK
}

func sourceFeedback(_, _ uintptr) uintptr { return dragDropSUseDefaultCursors }

// DoDragDrop drags data until next says to stop, running its own message
// loop, and returns the effect of the drop (none when cancelled or refused).
// The thread must have called OleInitialize.
func DoDragDrop(data DataObject, allowed uint32, next func(escape bool, keys uint32) DragStep) uint32 {
	oleTables()
	src := newOleObject(ole.sourceVT, &iidDropSource, &dragSource{next})
	if src == 0 || data == 0 {
		return DropEffectNone
	}
	defer oleRelease(src)
	effect := new(uint32)
	r, _ := pDoDragDrop.invoke(val(uintptr(data)), val(src), val(uintptr(allowed)), ref(effect))
	if uint32(r) != dragDropSDrop {
		return DropEffectNone
	}
	return *effect & allowed
}
