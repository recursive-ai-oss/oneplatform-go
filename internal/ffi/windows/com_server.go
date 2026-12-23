//go:build windows

package windows

import (
	"encoding/binary"
	"math"
	"sync"
	"syscall"
)

// This file is the call layer for COM objects that a Go program serves to the
// system. The scheme:
//
//   - Everything the system holds a pointer to (object blocks, method
//     tables, call stubs, BSTRs, SAFEARRAYs) lives in memory the system
//     allocated: process-heap blocks and executable pages. The Go collector
//     neither sees nor moves it, and no Go pointer is stored in it. An object
//     block holds integers only; the Go side finds its object from an integer
//     key kept in the block.
//   - Method entry points are callbacks made once and never freed (the
//     runtime allows about 2000); every object of a kind shares them.
//   - A Go value that backs an object stays reachable from a table the Go
//     side owns until the system's reference count reaches zero.

var (
	oleaut32 = systemLibrary("oleaut32.dll")
	uiacore  = systemLibrary("UIAutomationCore.dll")

	pGetProcessHeap          = lazy(kernel32, "GetProcessHeap")
	pLocaleNameToLCID        = lazy(kernel32, "LocaleNameToLCID")
	pHeapAlloc               = lazy(kernel32, "HeapAlloc")
	pHeapFree                = lazy(kernel32, "HeapFree")
	pVirtualAlloc            = lazy(kernel32, "VirtualAlloc")
	pFlushInstructionCache   = lazy(kernel32, "FlushInstructionCache")
	pGetCurrentProcess       = lazy(kernel32, "GetCurrentProcess")
	pSysAllocStringLen       = lazy(oleaut32, "SysAllocStringLen")
	pSysFreeString           = lazy(oleaut32, "SysFreeString")
	pSafeArrayCreateVector   = lazy(oleaut32, "SafeArrayCreateVector")
	pSafeArrayAccessData     = lazy(oleaut32, "SafeArrayAccessData")
	pSafeArrayUnaccessData   = lazy(oleaut32, "SafeArrayUnaccessData")
	pSafeArrayDestroy        = lazy(oleaut32, "SafeArrayDestroy")
	pUiaReturnRawProvider    = lazy(uiacore, "UiaReturnRawElementProvider")
	pUiaHostProviderFromHwnd = lazy(uiacore, "UiaHostProviderFromHwnd")
	pUiaRaiseAutomationEvent = lazy(uiacore, "UiaRaiseAutomationEvent")
	pUiaRaisePropertyChanged = lazy(uiacore, "UiaRaiseAutomationPropertyChangedEvent")
	pUiaRaiseStructure       = lazy(uiacore, "UiaRaiseStructureChangedEvent")
	pUiaRaiseNotification    = lazy(uiacore, "UiaRaiseNotificationEvent")
	pUiaDisconnectProvider   = lazy(uiacore, "UiaDisconnectProvider")
	pUiaNotSupported         = lazy(uiacore, "UiaGetReservedNotSupportedValue")
	pUiaClientsAreListening  = lazy(uiacore, "UiaClientsAreListening")
)

// AllocOS returns n zeroed bytes of process-heap memory, 0 on failure
// (https://learn.microsoft.com/windows/win32/api/heapapi/nf-heapapi-heapalloc).
// It is released with [FreeOS]. n is bounded by 1 MiB: these blocks hold
// object headers and short strings.
func AllocOS(n int) uintptr {
	if n <= 0 || n > 1<<20 {
		return 0
	}
	h, _ := pGetProcessHeap.Call()
	if h == 0 {
		return 0
	}
	const heapZeroMemory = 8
	p, _ := pHeapAlloc.Call(h, heapZeroMemory, uintptr(n))
	return p
}

// FreeOS releases a block from [AllocOS]
// (https://learn.microsoft.com/windows/win32/api/heapapi/nf-heapapi-heapfree).
func FreeOS(p uintptr) {
	if p == 0 {
		return
	}
	if h, _ := pGetProcessHeap.Call(); h != 0 {
		pHeapFree.Call(h, 0, p)
	}
}

// Callback makes a method entry point the system can call. The function
// receives the first four argument words (the object pointer and up to three
// more) and returns the HRESULT. Each call consumes one of the process's few
// callback slots, so a program makes a handful at start-up, never one per
// object.
func Callback(f func(a, b, c, d uintptr) uintptr) uintptr { return syscall.NewCallback(f) }

// Callback5 is [Callback] for a method with a fourth argument after the object
// pointer.
func Callback5(f func(a, b, c, d, e uintptr) uintptr) uintptr { return syscall.NewCallback(f) }

// ARM64 says which calling convention the process has, for the methods that
// take a structure by value.
const ARM64 = isARM64

// NewVtable builds a method table from entry points. The table is never
// freed: tables are made once per interface.
func NewVtable(methods ...uintptr) uintptr {
	if len(methods) == 0 || len(methods) > maxVtableIndex {
		return 0
	}
	p := AllocOS(8 * len(methods))
	if p == 0 {
		return 0
	}
	for i, m := range methods {
		Store(p+uintptr(i)*8, m)
	}
	return p
}

var thunks struct {
	sync.Mutex
	page, used uintptr
}

// DoubleThunk returns an entry point that forwards to target after moving
// floating-point arguments into the integer argument words a [Callback]
// reads. The runtime's callbacks see only integer registers, but a method
// taking a double receives it in a floating-point register (Microsoft x64
// calling convention: arguments 2 and 3 in XMM1 and XMM2, arm64: D0 and
// D1), so a method like IRangeValueProvider::SetValue(double) goes through
// this stub. n is the number of leading double arguments after the object
// pointer, 1 or 2; any pointer argument after them keeps its slot's word.
// Returns 0 when no executable memory is available.
// (https://learn.microsoft.com/cpp/build/x64-calling-convention,
// https://learn.microsoft.com/cpp/build/arm64-windows-abi-conventions)
func DoubleThunk(target uintptr, n int) uintptr {
	if n < 1 || n > 2 || target == 0 {
		return 0
	}
	const size = 32
	thunks.Lock()
	defer thunks.Unlock()
	if thunks.page == 0 || thunks.used+size > 4096 {
		const memCommitReserve, pageExecReadWrite = 0x3000, 0x40
		p, _ := pVirtualAlloc.Call(0, 4096, memCommitReserve, pageExecReadWrite)
		if p == 0 {
			return 0
		}
		thunks.page, thunks.used = p, 0
	}
	at := thunks.page + thunks.used
	thunks.used += size
	var code [size]byte
	if isARM64 {
		// mov x3, x1 (n==2: the out pointer moves to its integer slot);
		// fmov x1, d0; fmov x2, d1; ldr x16, #lit; br x16; .quad target
		var w []uint32
		if n == 2 {
			w = []uint32{0xAA0103E3, 0x9E660001, 0x9E660022}
		} else {
			w = []uint32{0x9E660001}
		}
		off := 0
		for _, v := range w {
			binary.LittleEndian.PutUint32(code[off:], v)
			off += 4
		}
		// ldr x16, [pc+8] reads the literal two instructions ahead.
		binary.LittleEndian.PutUint32(code[off:], 0x58000050)
		binary.LittleEndian.PutUint32(code[off+4:], 0xD61F0200)
		binary.LittleEndian.PutUint64(code[off+8:], uint64(target))
	} else {
		// movq rdx, xmm1 ; [movq r8, xmm2] ; mov rax, target ; jmp rax
		off := copy(code[:], []byte{0x66, 0x48, 0x0F, 0x7E, 0xCA})
		if n == 2 {
			off += copy(code[off:], []byte{0x66, 0x49, 0x0F, 0x7E, 0xD0})
		}
		code[off], code[off+1] = 0x48, 0xB8
		binary.LittleEndian.PutUint64(code[off+2:], uint64(target))
		code[off+10], code[off+11] = 0xFF, 0xE0
	}
	Store(at, code)
	proc, _ := pGetCurrentProcess.Call()
	pFlushInstructionCache.Call(proc, at, size)
	return at
}

// Variant is a VARIANT (https://learn.microsoft.com/windows/win32/api/oaidl/ns-oaidl-variant)
// on a 64-bit system.
type Variant struct {
	VT   uint16
	_    [3]uint16
	Data [2]uint64
}

// VARIANT type tags used by UI Automation properties.
const (
	VT_EMPTY   = 0
	VT_I4      = 3
	VT_R8      = 5
	VT_BSTR    = 8
	VT_BOOL    = 11
	VT_UNKNOWN = 13
	VT_ARRAY   = 0x2000
)

// VariantI4 is a 32-bit integer VARIANT.
func VariantI4(v int32) Variant { return Variant{VT: VT_I4, Data: [2]uint64{uint64(uint32(v))}} }

// VariantBool is a VARIANT_BOOL VARIANT (-1 true, 0 false).
func VariantBool(b bool) Variant {
	if b {
		return Variant{VT: VT_BOOL, Data: [2]uint64{0xFFFF}}
	}
	return Variant{VT: VT_BOOL}
}

// VariantR8 is a double VARIANT.
func VariantR8(f float64) Variant { return Variant{VT: VT_R8, Data: [2]uint64{math.Float64bits(f)}} }

// VariantBSTR is a string VARIANT. The BSTR belongs to the VARIANT: when the
// system receives it (a property value written to an out pointer) it frees
// it; otherwise call [ClearVariant].
func VariantBSTR(s string) Variant {
	return Variant{VT: VT_BSTR, Data: [2]uint64{uint64(NewBSTR(s))}}
}

// VariantUnknown is an interface pointer VARIANT. It takes over the caller's
// reference.
func VariantUnknown(p uintptr) Variant { return Variant{VT: VT_UNKNOWN, Data: [2]uint64{uint64(p)}} }

// VariantUnknowns is a SAFEARRAY of interface pointers from
// [NewSafeArrayUnknown]; whoever receives the VARIANT destroys the array.
func VariantUnknowns(psa uintptr) Variant {
	return Variant{VT: VT_ARRAY | VT_UNKNOWN, Data: [2]uint64{uint64(psa)}}
}

// maxLocaleName is LOCALE_NAME_MAX_LENGTH, the terminator included.
const maxLocaleName = 85

// LocaleNameToLCID returns the locale identifier of a BCP 47 tag, 0 when the
// system knows none
// (https://learn.microsoft.com/windows/win32/api/winnls/nf-winnls-localenametolcid).
func LocaleNameToLCID(tag string) uint32 {
	u := UTF16(tag)
	if len(u) < 2 || len(u) > maxLocaleName {
		return 0
	}
	tmp := AllocOS(len(u) * 2)
	if tmp == 0 {
		return 0
	}
	defer FreeOS(tmp)
	for i, c := range u {
		Store(tmp+uintptr(i)*2, c)
	}
	id, _ := pLocaleNameToLCID.Call(tmp, 0)
	return uint32(id)
}

// ClearVariant frees the BSTR a VARIANT owns.
func ClearVariant(v *Variant) {
	if v.VT == VT_BSTR && v.Data[0] != 0 {
		FreeBSTR(uintptr(v.Data[0]))
	}
	*v = Variant{}
}

// maxBSTRUnits bounds a string handed to or read from the system.
const maxBSTRUnits = 1 << 20

// NewBSTR allocates a BSTR holding s, 0 for the empty string or a failure
// (a NULL BSTR is the empty string)
// (https://learn.microsoft.com/windows/win32/api/oleauto/nf-oleauto-sysallocstringlen).
func NewBSTR(s string) uintptr {
	if s == "" {
		return 0
	}
	u := UTF16(s)
	u = u[:len(u)-1]
	if len(u) > maxBSTRUnits {
		u = u[:maxBSTRUnits]
	}
	tmp := AllocOS(len(u)*2 + 2)
	if tmp == 0 {
		return 0
	}
	defer FreeOS(tmp)
	for i, c := range u {
		Store(tmp+uintptr(i)*2, c)
	}
	b, _ := pSysAllocStringLen.Call(tmp, uintptr(len(u)))
	return b
}

// FreeBSTR releases a BSTR
// (https://learn.microsoft.com/windows/win32/api/oleauto/nf-oleauto-sysfreestring).
func FreeBSTR(b uintptr) {
	if b != 0 {
		pSysFreeString.Call(b)
	}
}

// ReadWString reads the NUL-terminated UTF-16 string at addr, at most max
// units; ok is false when it is not terminated within max. The caller of a
// COM method supplied the string, so its length is bounded here.
func ReadWString(addr uintptr, max int) (s string, ok bool) {
	if addr == 0 {
		return "", true
	}
	if max <= 0 || max > maxBSTRUnits {
		max = maxBSTRUnits
	}
	u := make([]uint16, 0, 32)
	for i := 0; i < max; i++ {
		c := Load[uint16](addr + uintptr(i)*2)
		if c == 0 {
			return FromUTF16(u), true
		}
		u = append(u, c)
	}
	return "", false
}

// NewSafeArrayI4 creates a one-dimensional SAFEARRAY of 32-bit integers, the
// form a runtime identifier takes
// (https://learn.microsoft.com/windows/win32/api/oleauto/nf-oleauto-safearraycreatevector).
// The receiver of the array destroys it. 0 on failure.
func NewSafeArrayI4(vals []int32) uintptr {
	if len(vals) == 0 || len(vals) > 1024 {
		return 0
	}
	psa, _ := pSafeArrayCreateVector.Call(VT_I4, 0, uintptr(len(vals)))
	if psa == 0 {
		return 0
	}
	cell := AllocOS(8)
	if cell == 0 {
		pSafeArrayDestroy.Call(psa)
		return 0
	}
	defer FreeOS(cell)
	if hr, _ := pSafeArrayAccessData.Call(psa, cell); int32(hr) < 0 {
		pSafeArrayDestroy.Call(psa)
		return 0
	}
	data := Load[uintptr](cell)
	for i, v := range vals {
		Store(data+uintptr(i)*4, v)
	}
	pSafeArrayUnaccessData.Call(psa)
	return psa
}

// UiaReturnRawElementProvider answers WM_GETOBJECT for UiaRootObjectId with
// the window's provider; with wparam, lparam and provider all zero it
// disconnects the window's provider
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiareturnrawelementprovider).
func UiaReturnRawElementProvider(hwnd, wparam, lparam, provider uintptr) uintptr {
	r, _ := pUiaReturnRawProvider.Call(hwnd, wparam, lparam, provider)
	return r
}

// UiaHostProviderFromHwnd stores the window's own provider at out, a pointer
// to a pointer-sized OS block
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiahostproviderfromhwnd).
func UiaHostProviderFromHwnd(hwnd, out uintptr) HRESULT {
	r, _ := pUiaHostProviderFromHwnd.Call(hwnd, out)
	return HRESULT(int32(r))
}

// UiaRaiseAutomationEvent raises an event for the element
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraiseautomationevent).
func UiaRaiseAutomationEvent(provider uintptr, event int32) HRESULT {
	r, _ := pUiaRaiseAutomationEvent.Call(provider, uintptr(event))
	return HRESULT(int32(r))
}

// UiaRaisePropertyChanged raises a property change. It frees the BSTRs of
// the VARIANTs it is given once the call returns
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraiseautomationpropertychangedevent).
func UiaRaisePropertyChanged(provider uintptr, property int32, old, new Variant) HRESULT {
	// UI Automation wants both values of one type. An old value the caller
	// does not know is a zero of the new value's type (for a Boolean, its
	// opposite, so the change is a change).
	if old.VT == VT_EMPTY && new.VT != VT_EMPTY {
		old = Variant{VT: new.VT}
		if new.VT == VT_BOOL && new.Data[0] == 0 {
			old.Data[0] = 0xFFFF
		}
	}
	// A VARIANT is 24 bytes, so it is passed by address in both 64-bit ABIs.
	blk := AllocOS(48)
	if blk == 0 {
		return HRESULT(-2147024882) // E_OUTOFMEMORY
	}
	defer FreeOS(blk)
	Store(blk, old)
	Store(blk+24, new)
	r, _ := pUiaRaisePropertyChanged.Call(provider, uintptr(property), blk, blk+24)
	ClearVariant(&old)
	ClearVariant(&new)
	return HRESULT(int32(r))
}

// UiaRaiseStructureChanged raises a structure change for the element whose
// runtime identifier is given (nil for none)
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraisestructurechangedevent).
func UiaRaiseStructureChanged(provider uintptr, change int32, runtimeID []int32) HRESULT {
	var blk uintptr
	if len(runtimeID) > 0 && len(runtimeID) <= 64 {
		if blk = AllocOS(4 * len(runtimeID)); blk == 0 {
			return HRESULT(-2147024882)
		}
		defer FreeOS(blk)
		for i, v := range runtimeID {
			Store(blk+uintptr(i)*4, v)
		}
	} else {
		runtimeID = nil
	}
	r, _ := pUiaRaiseStructure.Call(provider, uintptr(change), blk, uintptr(len(runtimeID)))
	return HRESULT(int32(r))
}

// UiaRaiseNotification raises a notification event, which assistive
// technology speaks
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaraisenotificationevent).
func UiaRaiseNotification(provider uintptr, kind, processing int32, text, activity string) HRESULT {
	t, a := NewBSTR(text), NewBSTR(activity)
	defer FreeBSTR(t)
	defer FreeBSTR(a)
	r, _ := pUiaRaiseNotification.Call(provider, uintptr(kind), uintptr(processing), t, a)
	return HRESULT(int32(r))
}

// maxSafeArray bounds the arrays handed to the system.
const maxSafeArray = 1 << 16

// NewSafeArrayUnknown creates a SAFEARRAY of interface pointers. The array
// takes over the caller's reference on each and releases it when destroyed
// (https://learn.microsoft.com/windows/win32/api/oleauto/nf-oleauto-safearraydestroy).
// 0 on failure, when the references stay the caller's.
func NewSafeArrayUnknown(ptrs []uintptr) uintptr { return newSafeArray(VT_UNKNOWN, ptrs) }

// NewSafeArrayR8 creates a SAFEARRAY of doubles, 0 on failure.
func NewSafeArrayR8(vals []float64) uintptr {
	words := make([]uintptr, len(vals))
	for i, v := range vals {
		words[i] = uintptr(math.Float64bits(v))
	}
	return newSafeArray(VT_R8, words)
}

// newSafeArray makes a one-dimensional array of 8-byte elements.
func newSafeArray(vt uintptr, words []uintptr) uintptr {
	if len(words) > maxSafeArray {
		return 0
	}
	psa, _ := pSafeArrayCreateVector.Call(vt, 0, uintptr(len(words)))
	if psa == 0 || len(words) == 0 {
		return psa
	}
	cell := AllocOS(8)
	if cell == 0 {
		pSafeArrayDestroy.Call(psa)
		return 0
	}
	defer FreeOS(cell)
	if hr, _ := pSafeArrayAccessData.Call(psa, cell); int32(hr) < 0 {
		pSafeArrayDestroy.Call(psa)
		return 0
	}
	data := Load[uintptr](cell)
	for i, w := range words {
		Store(data+uintptr(i)*8, w)
	}
	pSafeArrayUnaccessData.Call(psa)
	return psa
}

// VariantNotSupported is the value that says a text attribute is not
// supported
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiagetreservednotsupportedvalue).
// VT_EMPTY when it cannot be had.
func VariantNotSupported() Variant {
	cell := AllocOS(8)
	if cell == 0 {
		return Variant{}
	}
	defer FreeOS(cell)
	if hr, _ := pUiaNotSupported.Call(cell); int32(hr) < 0 {
		return Variant{}
	}
	return Variant{VT: VT_UNKNOWN, Data: [2]uint64{uint64(Load[uintptr](cell))}}
}

// UiaDisconnectProvider tells UI Automation to drop its references to the
// provider
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiadisconnectprovider).
func UiaDisconnectProvider(provider uintptr) HRESULT {
	r, _ := pUiaDisconnectProvider.Call(provider)
	return HRESULT(int32(r))
}

// UiaClientsAreListening reports whether any client has an event handler
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiaclientsarelistening).
func UiaClientsAreListening() bool {
	r, _ := pUiaClientsAreListening.Call()
	return r&0xFF != 0
}

// Geometry is a window's client area on the desktop in physical pixels, and
// its DPI.
type Geometry struct {
	X, Y, W, H int32
	DPI        uint32
}

// ClientGeometry reads a window's client rectangle and origin. It is safe to
// call from any thread.
func ClientGeometry(hwnd uintptr) (Geometry, bool) {
	blk := AllocOS(32)
	if blk == 0 {
		return Geometry{}, false
	}
	defer FreeOS(blk)
	if ok, _ := pGetClientRect.Call(hwnd, blk); ok == 0 {
		return Geometry{}, false
	}
	rc := Load[Rect](blk)
	Store(blk+16, Point{})
	if ok, _ := pClientToScreen.Call(hwnd, blk+16); ok == 0 {
		return Geometry{}, false
	}
	o := Load[Point](blk + 16)
	dpi, _ := pGetDpiForWindow.Call(hwnd)
	return Geometry{X: o.X, Y: o.Y, W: rc.Right - rc.Left, H: rc.Bottom - rc.Top, DPI: uint32(dpi)}, true
}

// UiaAvailable reports whether UIAutomationCore is present.
func UiaAvailable() bool { return pUiaReturnRawProvider.Available() }

var (
	pCreateEvent       = lazy(kernel32, "CreateEventW")
	pSetEvent          = lazy(kernel32, "SetEvent")
	pCloseHandle       = lazy(kernel32, "CloseHandle")
	pMsgWaitMultiple   = lazy(user32, "MsgWaitForMultipleObjectsEx")
	pPeekMessage       = lazy(user32, "PeekMessageW")
	pDispatchMessageOS = lazy(user32, "DispatchMessageW")
	pTranslateMessOS   = lazy(user32, "TranslateMessage")
)

// Signal is an auto-reset event that wakes a message-pumping thread.
type Signal uintptr

// NewSignal creates a signal
// (https://learn.microsoft.com/windows/win32/api/synchapi/nf-synchapi-createeventw).
func NewSignal() (Signal, bool) {
	h, _ := pCreateEvent.Call(0, 0, 0, 0)
	return Signal(h), h != 0
}

// Set wakes the waiter.
func (s Signal) Set() { pSetEvent.Call(uintptr(s)) }

// Close releases the signal; it must not be used afterwards.
func (s Signal) Close() { pCloseHandle.Call(uintptr(s)) }

// WaitAndPump blocks the thread until the signal is set, dispatching the
// thread's window messages meanwhile, and reports whether the signal was
// set. A thread that owns windows, as UI Automation's event machinery may
// make it, has to keep pumping its queue
// (https://learn.microsoft.com/windows/win32/api/winuser/nf-winuser-msgwaitformultipleobjectsex).
func (s Signal) WaitAndPump() bool {
	blk := AllocOS(64)
	if blk == 0 {
		return true
	}
	defer FreeOS(blk)
	const qsAllInput, infinite = 0x04FF, 0xFFFFFFFF
	for {
		h := AllocOS(8)
		if h == 0 {
			return true
		}
		Store(h, uintptr(s))
		r, _ := pMsgWaitMultiple.Call(1, h, infinite, qsAllInput, 0)
		FreeOS(h)
		if uint32(r) == 0 {
			return true
		}
		const pmRemove = 1
		for {
			if ok, _ := pPeekMessage.Call(blk, 0, 0, 0, pmRemove); ok == 0 {
				break
			}
			pTranslateMessOS.Call(blk)
			pDispatchMessageOS.Call(blk)
		}
	}
}
