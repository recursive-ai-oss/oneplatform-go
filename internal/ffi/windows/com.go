//go:build windows

package windows

// GUID is a COM interface or class identifier
// (https://learn.microsoft.com/windows/win32/api/guiddef/ns-guiddef-guid).
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// HRESULT is a COM result; negative values are failures
// (https://learn.microsoft.com/windows/win32/com/com-error-codes-1).
type HRESULT int32

// Failed reports a failure code.
func (h HRESULT) Failed() bool { return h < 0 }

// Error makes a failed HRESULT an error value.
func (h HRESULT) Error() string { return "windows: HRESULT 0x" + hex32(uint32(h)) }

func hex32(v uint32) string {
	const d = "0123456789abcdef"
	var b [8]byte
	for i := 7; i >= 0; i-- {
		b[i] = d[v&15]
		v >>= 4
	}
	return string(b[:])
}

// Release calls IUnknown::Release (vtable slot 2).
func Release(obj uintptr) { VtblCall(obj, 2) }

// CoInitialize enters the calling thread into a COM apartment
// (https://learn.microsoft.com/windows/win32/api/combaseapi/nf-combaseapi-coinitializeex);
// mta selects the multithreaded apartment.
func CoInitialize(mta bool) HRESULT {
	flag := uintptr(2) // COINIT_APARTMENTTHREADED
	if mta {
		flag = 0 // COINIT_MULTITHREADED
	}
	r, _ := lazy(ole32, "CoInitializeEx").Call(0, flag)
	return HRESULT(int32(r))
}
