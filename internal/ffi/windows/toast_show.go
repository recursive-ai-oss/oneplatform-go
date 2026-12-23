//go:build windows

package windows

import (
	"runtime"
	"sync"
	"unsafe"
)

// Showing toasts: Windows.UI.Notifications through the Windows Runtime ABI
// (https://learn.microsoft.com/windows/apps/develop/notifications/app-notifications/send-local-toast-cpp-uwp).
// Interface identifiers and method order are those of the Windows SDK header
// windows.ui.notifications.h; slots count IUnknown's three and IInspectable's
// three methods first.
var (
	pRoActivateInstance         = lazy(combase, "RoActivateInstance")
	pWindowsGetStringRawBuffer  = lazy(combase, "WindowsGetStringRawBuffer")
	iidXMLDocumentIO            = GUID{0x6CD0E74E, 0xEE65, 0x4489, [8]byte{0x9E, 0xBF, 0xCA, 0x43, 0xE8, 0x7B, 0xA6, 0x37}}
	iidXMLDocument              = GUID{0xF7F3A506, 0x1E87, 0x42D6, [8]byte{0xBC, 0xFB, 0xB8, 0xC8, 0x09, 0xFA, 0x54, 0x94}}
	iidToastNotificationFactory = GUID{0x04124B20, 0x82C6, 0x4229, [8]byte{0xB1, 0x09, 0xFD, 0x9E, 0xD4, 0x66, 0x2B, 0x53}}
	iidToastActivatedArgs       = GUID{0xE3BF92F3, 0xC197, 0x436F, [8]byte{0x82, 0x65, 0x06, 0x25, 0x82, 0x4F, 0x8D, 0xAC}}
	iidToastDismissedArgs       = GUID{0x3F89D935, 0xD9CB, 0x4538, [8]byte{0xA0, 0xF0, 0xFF, 0xE7, 0x65, 0x99, 0x38, 0xF8}}
	iidActivatedHandler         = GUID{0xAB54DE2D, 0x97D9, 0x5528, [8]byte{0xB6, 0xAD, 0x10, 0x5A, 0xFE, 0x15, 0x65, 0x30}}
	iidDismissedHandler         = GUID{0x61C2402F, 0x0ED0, 0x5A18, [8]byte{0xAB, 0x69, 0x59, 0xF4, 0xAA, 0x99, 0xA3, 0x68}}
	iidUnknown                  = GUID{0, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidAgileObject              = GUID{0x94EA2B94, 0xE9CC, 0x49E0, [8]byte{0xC0, 0xFF, 0xEE, 0x64, 0xCA, 0x8F, 0x5B, 0x90}}
)

const (
	slotLoadXML          = 6  // IXmlDocumentIO.LoadXml
	slotCreateToast      = 6  // IToastNotificationFactory.CreateToastNotification
	slotShow             = 6  // IToastNotifier.Show
	slotHide             = 7  // IToastNotifier.Hide
	slotAddDismissed     = 9  // IToastNotification.add_Dismissed
	slotAddActivated     = 11 // IToastNotification.add_Activated
	slotActivatedArgs    = 6  // IToastActivatedEventArgs.get_Arguments
	slotDismissedReason  = 6  // IToastDismissedEventArgs.get_Reason
	maxToastArgumentsLen = 4096
)

// hstring makes an HSTRING of s; free releases it.
func hstring(s string) (h uintptr, free func(), err error) {
	u := UTF16(s)
	if r, _ := pWindowsCreateString.invoke(elems(u), val(uintptr(len(u)-1)), ref(&h)); int32(r) != 0 {
		return 0, nil, HRESULT(int32(r))
	}
	return h, func() { pWindowsDeleteString.Call(h) }, nil
}

func queryInterface(obj uintptr, iid *GUID) (uintptr, error) {
	var out uintptr
	if hr := vtblInvoke(obj, 0, ref(iid), ref(&out)); hr.Failed() {
		return 0, hr
	}
	return out, nil
}

func activationFactory(class string, iid *GUID) (uintptr, error) {
	h, free, err := hstring(class)
	if err != nil {
		return 0, err
	}
	defer free()
	var out uintptr
	if r, _ := pRoGetActivationFactry.invoke(val(h), ref(iid), ref(&out)); int32(r) < 0 {
		return 0, HRESULT(int32(r))
	}
	return out, nil
}

// loadXML returns a Windows.Data.Xml.Dom.XmlDocument holding doc.
func loadXML(doc string) (uintptr, error) {
	class, free, err := hstring("Windows.Data.Xml.Dom.XmlDocument")
	if err != nil {
		return 0, err
	}
	defer free()
	var inspectable uintptr
	if r, _ := pRoActivateInstance.invoke(val(class), ref(&inspectable)); int32(r) < 0 {
		return 0, HRESULT(int32(r))
	}
	defer Release(inspectable)
	io, err := queryInterface(inspectable, &iidXMLDocumentIO)
	if err != nil {
		return 0, err
	}
	defer Release(io)
	text, freeText, err := hstring(doc)
	if err != nil {
		return 0, err
	}
	defer freeText()
	if hr := VtblCall(io, slotLoadXML, text); hr.Failed() {
		return 0, hr
	}
	return queryInterface(inspectable, &iidXMLDocument)
}

// Toast is a shown notification of the calling packaged application.
type Toast struct {
	notifier, note uintptr
}

// ShowToast shows the toast described by the XML document doc. activated is
// called with the arguments of the button or body the user chose, dismissed
// with the ToastDismissalReason; both run on a system thread. The process
// must have a package identity.
func ShowToast(doc string, activated func(args string), dismissed func(reason int)) (*Toast, error) {
	if !pRoGetActivationFactry.Available() {
		return nil, ErrNotFound
	}
	runtime.LockOSThread() // the calls below share one apartment
	defer runtime.UnlockOSThread()
	pRoInitialize.Call(1) // RO_INIT_MULTITHREADED; already-initialised is fine
	xml, err := loadXML(doc)
	if err != nil {
		return nil, err
	}
	defer Release(xml)
	factory, err := activationFactory("Windows.UI.Notifications.ToastNotification", &iidToastNotificationFactory)
	if err != nil {
		return nil, err
	}
	defer Release(factory)
	manager, err := activationFactory("Windows.UI.Notifications.ToastNotificationManager", &iidToastManagerStatics)
	if err != nil {
		return nil, err
	}
	defer Release(manager)
	t := &Toast{}
	if hr := vtblInvoke(factory, slotCreateToast, val(xml), ref(&t.note)); hr.Failed() {
		return nil, hr
	}
	if hr := vtblInvoke(manager, slotCreateToastNotifier, ref(&t.notifier)); hr.Failed() {
		t.Release()
		return nil, hr
	}
	for _, h := range []struct {
		slot int
		iid  *GUID
		on   func(uintptr)
	}{
		{slotAddActivated, &iidActivatedHandler, func(args uintptr) {
			if args != 0 {
				activated(toastArguments(args))
			}
		}},
		{slotAddDismissed, &iidDismissedHandler, func(args uintptr) {
			if args != 0 {
				dismissed(toastReason(args))
			}
		}},
	} {
		obj := newHandler(h.iid, h.on)
		if obj == 0 {
			t.Release()
			return nil, ErrNotFound
		}
		var token int64
		hr := vtblInvoke(t.note, h.slot, val(obj), ref(&token))
		Release(obj) // the notification holds its own reference
		if hr.Failed() {
			t.Release()
			return nil, hr
		}
	}
	if hr := VtblCall(t.notifier, slotShow, t.note); hr.Failed() {
		t.Release()
		return nil, hr
	}
	return t, nil
}

// Hide withdraws the toast from the screen and the notification centre.
func (t *Toast) Hide() {
	if t.note != 0 {
		VtblCall(t.notifier, slotHide, t.note)
	}
}

// Release drops the references; the toast stays where it is.
func (t *Toast) Release() {
	if t.note != 0 {
		Release(t.note)
	}
	if t.notifier != 0 {
		Release(t.notifier)
	}
	t.note, t.notifier = 0, 0
}

func toastArguments(args uintptr) string {
	a, err := queryInterface(args, &iidToastActivatedArgs)
	if err != nil {
		return ""
	}
	defer Release(a)
	var h uintptr
	if hr := vtblInvoke(a, slotActivatedArgs, ref(&h)); hr.Failed() || h == 0 {
		return ""
	}
	defer pWindowsDeleteString.Call(h)
	var n uint32
	p, _ := pWindowsGetStringRawBuffer.invoke(val(h), ref(&n))
	if n > maxToastArgumentsLen {
		return ""
	}
	s, _ := ReadWString(p, int(n)+1)
	return s
}

func toastReason(args uintptr) int {
	a, err := queryInterface(args, &iidToastDismissedArgs)
	if err != nil {
		return 0
	}
	defer Release(a)
	var r int32
	if hr := vtblInvoke(a, slotDismissedReason, ref(&r)); hr.Failed() {
		return 0
	}
	return int(r)
}

// The event handlers are COM objects served from Go: a block of OS memory
// holding the method table and a key, with the Go side kept in a map until the
// system's last reference goes.
type handler struct {
	iid  *GUID
	on   func(args uintptr)
	refs int
}

var handlers struct {
	sync.Mutex
	m map[uintptr]*handler
}

var handlerVtable = sync.OnceValue(func() uintptr {
	const noInterface = 0x80004002
	query := Callback(func(this, riid, out, _ uintptr) uintptr {
		handlers.Lock()
		defer handlers.Unlock()
		h := handlers.m[this]
		if h == nil || out == 0 || riid == 0 {
			return noInterface
		}
		if id := Load[GUID](riid); id != iidUnknown && id != iidAgileObject && id != *h.iid {
			Store(out, uintptr(0))
			return noInterface
		}
		h.refs++
		Store(out, this)
		return 0
	})
	count := func(by int) uintptr {
		return Callback(func(this, _, _, _ uintptr) uintptr {
			handlers.Lock()
			defer handlers.Unlock()
			h := handlers.m[this]
			if h == nil {
				return 0
			}
			h.refs += by
			n := h.refs
			if n <= 0 {
				delete(handlers.m, this)
				FreeOS(this)
			}
			return uintptr(n)
		})
	}
	invoke := Callback(func(this, _, args, _ uintptr) uintptr {
		handlers.Lock()
		h := handlers.m[this]
		handlers.Unlock()
		if h != nil {
			h.on(args)
		}
		return 0
	})
	return NewVtable(query, count(1), count(-1), invoke)
})

// newHandler returns a handler object with one reference, or 0. on gets the
// event's arguments, which are 0 for an event that has none.
func newHandler(iid *GUID, on func(uintptr)) uintptr {
	vt := handlerVtable()
	obj := AllocOS(int(unsafe.Sizeof(uintptr(0))))
	if vt == 0 || obj == 0 {
		FreeOS(obj)
		return 0
	}
	Store(obj, vt)
	handlers.Lock()
	defer handlers.Unlock()
	if handlers.m == nil {
		handlers.m = map[uintptr]*handler{}
	}
	handlers.m[obj] = &handler{iid: iid, on: on, refs: 1}
	return obj
}
