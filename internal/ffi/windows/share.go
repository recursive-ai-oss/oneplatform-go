//go:build windows

package windows

import (
	"context"
	"errors"
	"time"
)

// The share interface: Windows.ApplicationModel.DataTransfer through the
// Windows Runtime ABI, reached from a desktop window by
// IDataTransferManagerInterop
// (https://learn.microsoft.com/windows/win32/api/shobjidl_core/nn-shobjidl_core-idatatransfermanagerinterop).
// Interface identifiers and method order are those of the Windows SDK
// headers; slots count IUnknown's three and IInspectable's three first, except
// on the interop interface, which has IUnknown's only.
var (
	iidTransferInterop = GUID{0x3A3DCD6C, 0x3EAB, 0x43DC, [8]byte{0xBC, 0xDE, 0x45, 0x67, 0x1C, 0xE8, 0x00, 0xC8}}
	iidTransferManager = GUID{0xA5CAEE9B, 0x8708, 0x49D1, [8]byte{0x8D, 0x36, 0x67, 0xD2, 0x5A, 0x8D, 0xA0, 0x0C}}
	iidDataPackage     = GUID{0x61EBF5C7, 0xEFEA, 0x4346, [8]byte{0x95, 0x54, 0x98, 0x1D, 0x7E, 0x19, 0x8F, 0xFE}}
	iidDataPackage2    = GUID{0x041C1FE9, 0x2409, 0x45E1, [8]byte{0xA5, 0x38, 0x4C, 0x53, 0xEE, 0xEE, 0x04, 0xA7}}
	iidDataPackage3    = GUID{0x88F31F5D, 0x787B, 0x4D32, [8]byte{0x96, 0x5A, 0xA9, 0x83, 0x81, 0x05, 0xA0, 0x56}}
	iidDataPackage4    = GUID{0x13A24EC8, 0x9382, 0x536F, [8]byte{0x85, 0x2A, 0x30, 0x45, 0xE1, 0xB2, 0x9A, 0x3B}}
	iidUriFactory      = GUID{0x44A9796F, 0x723E, 0x4FDF, [8]byte{0xA2, 0x18, 0x03, 0x3E, 0x75, 0xB0, 0xC0, 0x84}}
	iidFolderStatics   = GUID{0x08F327FF, 0x85D5, 0x48B9, [8]byte{0xAE, 0xE9, 0x28, 0x51, 0x1E, 0x33, 0x9F, 0x9F}}
	iidAsyncInfo       = GUID{0x00000036, 0x0000, 0x0000, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// ShareContent is what a data package is filled with. Title must not be empty.
// Items is an IIterable<IStorageItem> from [StorageItems], or 0.
type ShareContent struct {
	Title, Text, URL string
	Items            uintptr
}

// InitShareThread enters the Windows Runtime on the calling thread, which the
// caller has locked; a thread already in an apartment stays in it.
func InitShareThread() { pRoInitialize.Call(1) } // RO_INIT_MULTITHREADED

// await waits for an IAsyncOperation and returns its result.
func await(ctx context.Context, op uintptr) (uintptr, error) {
	defer Release(op)
	info, err := queryInterface(op, &iidAsyncInfo)
	if err != nil {
		return 0, err
	}
	defer Release(info)
	for {
		var status int32
		if hr := vtblInvoke(info, 7 /* get_Status */, ref(&status)); hr.Failed() {
			return 0, hr
		}
		switch status {
		case 0: // Started
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
			continue
		case 1: // Completed
			var out uintptr
			if hr := vtblInvoke(op, 8 /* GetResults */, ref(&out)); hr.Failed() {
				return 0, hr
			}
			return out, nil
		}
		var code int32
		vtblInvoke(info, 8 /* get_ErrorCode */, ref(&code))
		if code >= 0 {
			code = -2147467260 // E_ABORT: cancelled without a reason
		}
		return 0, HRESULT(code)
	}
}

// StorageItems returns the files of a folder as an IIterable<IStorageItem>,
// whose identifier iid is; release it with Release.
func StorageItems(ctx context.Context, folder string, iid GUID) (uintptr, error) {
	statics, err := activationFactory("Windows.Storage.StorageFolder", &iidFolderStatics)
	if err != nil {
		return 0, err
	}
	defer Release(statics)
	path, free, err := hstring(folder)
	if err != nil {
		return 0, err
	}
	defer free()
	var op uintptr
	if hr := vtblInvoke(statics, 6 /* GetFolderFromPathAsync */, val(path), ref(&op)); hr.Failed() {
		return 0, hr
	}
	dir, err := await(ctx, op)
	if err != nil {
		return 0, err
	}
	defer Release(dir)
	if hr := vtblInvoke(dir, 15 /* IStorageFolder.GetItemsAsync */, ref(&op)); hr.Failed() {
		return 0, hr
	}
	list, err := await(ctx, op)
	if err != nil {
		return 0, err
	}
	defer Release(list)
	return queryInterface(list, &iid)
}

// FillDataPackage puts c into a DataPackage.
func FillDataPackage(pkg uintptr, c ShareContent) error {
	data, err := queryInterface(pkg, &iidDataPackage)
	if err != nil {
		return err
	}
	defer Release(data)
	var props uintptr
	if hr := vtblInvoke(data, 7 /* get_Properties */, ref(&props)); hr.Failed() {
		return hr
	}
	defer Release(props)
	set := func(obj uintptr, slot int, s string) error {
		h, free, err := hstring(s)
		if err != nil {
			return err
		}
		defer free()
		if hr := VtblCall(obj, slot, h); hr.Failed() {
			return hr
		}
		return nil
	}
	if err := set(props, 7 /* put_Title */, c.Title); err != nil {
		return err
	}
	if c.Text != "" {
		if err := set(data, 16 /* SetText */, c.Text); err != nil {
			return err
		}
	}
	if c.URL != "" {
		if err := setWebLink(data, c.URL); err != nil {
			return err
		}
	}
	if c.Items != 0 {
		if hr := VtblCall(data, 22 /* SetStorageItemsReadOnly */, c.Items); hr.Failed() {
			return hr
		}
	}
	return nil
}

func setWebLink(data uintptr, address string) error {
	factory, err := activationFactory("Windows.Foundation.Uri", &iidUriFactory)
	if err != nil {
		return err
	}
	defer Release(factory)
	h, free, err := hstring(address)
	if err != nil {
		return err
	}
	defer free()
	var uri uintptr
	if hr := vtblInvoke(factory, 6 /* CreateUri */, val(h), ref(&uri)); hr.Failed() {
		return hr
	}
	defer Release(uri)
	second, err := queryInterface(data, &iidDataPackage2)
	if err != nil {
		return err
	}
	defer Release(second)
	if hr := VtblCall(second, 7 /* SetWebLink */, uri); hr.Failed() {
		return hr
	}
	return nil
}

// NewDataPackage makes an empty DataPackage, as the share interface hands one
// to be filled.
func NewDataPackage() (uintptr, error) {
	h, free, err := hstring("Windows.ApplicationModel.DataTransfer.DataPackage")
	if err != nil {
		return 0, err
	}
	defer free()
	var obj uintptr
	if r, _ := pRoActivateInstance.invoke(val(h), ref(&obj)); int32(r) < 0 {
		return 0, HRESULT(int32(r))
	}
	return obj, nil
}

// PackageHas reports whether a DataPackage offers a clipboard format.
func PackageHas(pkg uintptr, format string) (bool, error) {
	data, err := queryInterface(pkg, &iidDataPackage)
	if err != nil {
		return false, err
	}
	defer Release(data)
	var view uintptr
	if hr := vtblInvoke(data, 6 /* GetView */, ref(&view)); hr.Failed() {
		return false, hr
	}
	defer Release(view)
	h, free, err := hstring(format)
	if err != nil {
		return false, err
	}
	defer free()
	var has uint8
	if hr := vtblInvoke(view, 10 /* Contains */, val(h), ref(&has)); hr.Failed() {
		return false, hr
	}
	return has != 0, nil
}

// ShareUI is the share interface of one window, shown once.
type ShareUI struct {
	manager           uintptr
	requested, chosen int64
}

// ShareEvents are the handlers of one share and the identifiers of their
// TypedEventHandler instances. Windows may call them on any thread, also after
// the interface is closed, so they must not block.
type ShareEvents struct {
	RequestedIID, ChosenIID, CompletedIID, CanceledIID GUID
	// Filled hears how filling the package went.
	Filled func(error)
	// Chosen hears that a target was picked or that the share completed.
	Chosen func()
	// Canceled hears that the share was canceled.
	Canceled func()
}

// ShowShareUI asks Windows for its share interface over hwnd, on hwnd's thread,
// which has entered COM. Close it on the same thread.
func ShowShareUI(hwnd uintptr, c ShareContent, ev ShareEvents) (*ShareUI, error) {
	interop, err := activationFactory("Windows.ApplicationModel.DataTransfer.DataTransferManager", &iidTransferInterop)
	if err != nil {
		return nil, err
	}
	defer Release(interop)
	ui := &ShareUI{}
	if hr := vtblInvoke(interop, 3 /* GetForWindow */, val(hwnd), ref(&iidTransferManager), ref(&ui.manager)); hr.Failed() {
		return nil, hr
	}
	fail := func(err error) (*ShareUI, error) { ui.Close(); return nil, err }
	add := func(slot int, iid GUID, token *int64, on func(uintptr)) error {
		obj := newHandler(&iid, on)
		if obj == 0 {
			return ErrNotFound
		}
		defer Release(obj) // the manager holds its own reference
		if hr := vtblInvoke(ui.manager, slot, val(obj), ref(token)); hr.Failed() {
			return hr
		}
		return nil
	}
	if err := add(6 /* add_DataRequested */, ev.RequestedIID, &ui.requested, func(args uintptr) {
		if args != 0 {
			ev.Filled(answerRequest(args, c, ev))
		}
	}); err != nil {
		return fail(err)
	}
	if err := add(8 /* add_TargetApplicationChosen */, ev.ChosenIID, &ui.chosen, func(uintptr) { ev.Chosen() }); err != nil {
		return fail(err)
	}
	if hr := vtblInvoke(interop, 4 /* ShowShareUIForWindow */, val(hwnd)); hr.Failed() {
		return fail(hr)
	}
	return ui, nil
}

// answerRequest fills the package of a DataRequestedEventArgs.
func answerRequest(args uintptr, c ShareContent, ev ShareEvents) error {
	var request, pkg uintptr
	if hr := vtblInvoke(args, 6 /* get_Request */, ref(&request)); hr.Failed() {
		return hr
	}
	defer Release(request)
	if hr := vtblInvoke(request, 6 /* get_Data */, ref(&pkg)); hr.Failed() {
		return hr
	}
	defer Release(pkg)
	// An event this Windows lacks is left out; the watch over the screen still
	// ends the share.
	ListenDataPackage(pkg, ev)
	return FillDataPackage(pkg, c)
}

// ListenDataPackage asks a DataPackage to say how its share ends:
// DataPackage.ShareCompleted, since Windows 10 1703, and
// DataPackage.ShareCanceled, since Windows 10 2004
// (https://learn.microsoft.com/uwp/api/windows.applicationmodel.datatransfer.datapackage).
// An older Windows lacks one or both and the error says so. The package holds
// the handlers until Windows destroys it.
func ListenDataPackage(pkg uintptr, ev ShareEvents) error {
	add := func(iface, handler GUID, on func()) error {
		source, err := queryInterface(pkg, &iface)
		if err != nil {
			return err
		}
		defer Release(source)
		obj := newHandler(&handler, func(uintptr) { on() })
		if obj == 0 {
			return ErrNotFound
		}
		defer Release(obj)
		var token int64
		if hr := vtblInvoke(source, 6 /* add_Share... */, val(obj), ref(&token)); hr.Failed() {
			return hr
		}
		return nil
	}
	return errors.Join(
		add(iidDataPackage3, ev.CompletedIID, ev.Chosen),
		add(iidDataPackage4, ev.CanceledIID, ev.Canceled))
}

// Close stops listening and lets the manager go.
func (ui *ShareUI) Close() {
	if ui.manager == 0 {
		return
	}
	// An EventRegistrationToken is one 64-bit word, passed by value.
	if ui.requested != 0 {
		VtblCall(ui.manager, 7 /* remove_DataRequested */, uintptr(ui.requested))
	}
	if ui.chosen != 0 {
		VtblCall(ui.manager, 9 /* remove_TargetApplicationChosen */, uintptr(ui.chosen))
	}
	Release(ui.manager)
	ui.manager = 0
}
