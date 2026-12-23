package uia

import (
	"syscall"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// method calls the method at index i of a COM object's table.
func method(obj uintptr, i int, args ...uintptr) uint32 {
	fn := w32.Load[uintptr](w32.Load[uintptr](obj) + uintptr(i)*8)
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return uint32(r)
}

// get calls a method whose last argument receives the answer.
func get[T any](t *testing.T, obj uintptr, i int, args ...uintptr) T {
	t.Helper()
	out := w32.AllocOS(64)
	defer w32.FreeOS(out)
	if hr := method(obj, i, append(args, out)...); hr != sOK {
		t.Fatalf("method %d: HRESULT %#x", i, hr)
	}
	return w32.Load[T](out)
}

// TestPatternsThroughCOM calls the Grid, Table and Text patterns the way the
// system does, through their method tables. It needs no window.
func TestPatternsThroughCOM(t *testing.T) {
	if !w32.UiaAvailable() {
		t.Skip("no UI Automation")
	}
	upper := w32.SystemProc("oleaut32.dll", "SafeArrayGetUBound")
	element := w32.SystemProc("oleaut32.dll", "SafeArrayGetElement")
	destroy := w32.SystemProc("oleaut32.dll", "SafeArrayDestroy")
	// items reads a SAFEARRAY of interfaces; each comes back with a reference.
	items := func(psa uintptr) []uintptr {
		cell := w32.AllocOS(16)
		defer w32.FreeOS(cell)
		upper.Call(psa, 1, cell)
		var all []uintptr
		for i := range int(w32.Load[int32](cell)) + 1 {
			w32.Store(cell, int32(i))
			element.Call(psa, cell, cell+8)
			all = append(all, w32.Load[uintptr](cell+8))
		}
		destroy.Call(psa)
		return all
	}
	tree := nodes{
		1: {Role: a11y.RoleGroup, Children: []a11y.NodeID{2, 9}},
		2: {Parent: 1, Role: a11y.RoleTable, Children: []a11y.NodeID{3, 4}},
		3: {Parent: 2, Role: a11y.RoleRow, Children: []a11y.NodeID{5}},
		4: {Parent: 2, Role: a11y.RoleRow, Children: []a11y.NodeID{6}},
		5: {Parent: 3, Role: a11y.RoleColumnHeader},
		6: {Parent: 4, Role: a11y.RoleCell},
		9: {Parent: 1, Role: a11y.RoleTextArea, Text: "one two\nthree", SelectionStart: 4, SelectionEnd: 7},
	}
	b := &Bridge{p: tree, elems: map[a11y.NodeID]*elem{}}
	pattern := func(id a11y.NodeID, pat uintptr) uintptr {
		e := b.acquire(id)
		if e == nil {
			t.Fatal("no element")
		}
		p := get[uintptr](t, e.slot(kSimple), 4, pat) // GetPatternProvider
		if p == 0 {
			t.Fatalf("node %d does not offer pattern %d", id, pat)
		}
		return p
	}

	grid := pattern(2, patGrid)
	if rows, cols := get[int32](t, grid, 4), get[int32](t, grid, 5); rows != 2 || cols != 1 {
		t.Errorf("grid %dx%d, want 2x1", rows, cols)
	}
	if get[uintptr](t, grid, 3, 1, 0) == 0 {
		t.Error("no element at row 1")
	}
	if hr := method(grid, 3, 9, 0, w32.AllocOS(8)); hr != eInvalidArg {
		t.Errorf("GetItem outside the grid: %#x", hr)
	}
	if row := get[int32](t, pattern(6, patGridItem), 3); row != 1 {
		t.Errorf("cell in row %d", row)
	}
	if h := items(get[uintptr](t, pattern(6, patTableItem), 4)); len(h) != 1 {
		t.Errorf("%d column headers", len(h))
	}
	if h := items(get[uintptr](t, pattern(2, patTable), 4)); len(h) != 1 {
		t.Errorf("%d headers of the table", len(h))
	}

	text := pattern(9, patText)
	said := func(r uintptr) string {
		s, _ := w32.ReadWString(get[uintptr](t, r, 12, ^uintptr(0)), 100) // GetText(-1)
		return s
	}
	doc := get[uintptr](t, text, 7)
	if got := said(doc); got != "one two\nthree" {
		t.Errorf("document %q", got)
	}
	sel := items(get[uintptr](t, text, 3))
	if len(sel) != 1 || said(sel[0]) != "two" {
		t.Fatalf("selection: %d ranges", len(sel))
	}
	if hr := method(sel[0], 6, unitLine); hr != sOK || said(sel[0]) != "one two\n" {
		t.Errorf("line: %#x %q", hr, said(sel[0]))
	}
	if n := get[int32](t, sel[0], 13, unitLine, 1); n != 1 || said(sel[0]) != "three" { // Move
		t.Errorf("next line: %d %q", n, said(sel[0]))
	}
	if n := get[int32](t, sel[0], 5, endpointStart, doc, endpointStart); n <= 0 { // CompareEndpoints
		t.Errorf("compare: %d", n)
	}
	if v := get[w32.Variant](t, doc, 9, attrIsReadOnly); v.VT != w32.VT_BOOL {
		t.Errorf("IsReadOnly is a VARIANT of type %d", v.VT)
	}
	if v := get[w32.Variant](t, doc, 9, 40005); v.VT != w32.VT_UNKNOWN { // FontName
		t.Errorf("an unsupported attribute is a VARIANT of type %d", v.VT)
	}
}
