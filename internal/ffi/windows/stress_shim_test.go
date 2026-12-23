//go:build windows

package windows

var pCompareStringOrdinal = lazy(kernel32, "CompareStringOrdinal")

// compareOrdinal reports whether the system reads a and b as equal
// (https://learn.microsoft.com/windows/win32/api/stringapiset/nf-stringapiset-comparestringordinal).
func compareOrdinal(a, b []uint16) bool {
	r, _ := pCompareStringOrdinal.invoke(elems(a), val(uintptr(len(a))), elems(b), val(uintptr(len(b))), val(0))
	return r == 2 // CSTR_EQUAL
}

// sendText and sendData pass Go memory to SendMessageW the way the package's
// wrappers pass it to any function.
func sendText(h uintptr, u []uint16) {
	pSendMessageW.invoke(val(h), val(testSetText), val(0), elems(u))
}

func sendData(h uintptr, c *copyData) {
	pSendMessageW.invoke(val(h), val(testCopyData), val(0), ref(c))
}
