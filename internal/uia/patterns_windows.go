//go:build windows

package uia

import (
	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// The Grid, GridItem, Table, TableItem and Text patterns
// (uiautomationcore.h gives each interface's method order).

// invalidOperation is UIA_E_INVALIDOPERATION.
const invalidOperation = 0x80131509

// patternTables builds their method tables; m wraps a method of an element.
func patternTables(qi, ar, rl uintptr, m func(func(e *elem, a, b, c uintptr) uint32) uintptr) {
	out := func(f func(e *elem, out uintptr) uint32) uintptr {
		return m(func(e *elem, a, _, _ uintptr) uint32 {
			if a == 0 {
				return ePointer
			}
			w32.Store(a, uintptr(0))
			return f(e, a)
		})
	}
	number := func(f func(e *elem) (int32, bool)) uintptr {
		return m(func(e *elem, a, _, _ uintptr) uint32 {
			v, ok := f(e)
			if !ok {
				return elementGone
			}
			return putI32(a, v)
		})
	}
	place := func(f func(c a11ytree.Cell) int) uintptr {
		return number(func(e *elem) (int32, bool) {
			_, _, c, ok := e.cell()
			if !ok {
				return 0, false
			}
			return int32(f(c)), true
		})
	}
	headers := func(role a11y.Role) uintptr {
		return out(func(e *elem, a uintptr) uint32 {
			return e.putElements(a, e.b.layout(e.nodeID()).Headers(role))
		})
	}
	headersOf := func(role a11y.Role) uintptr {
		return out(func(e *elem, a uintptr) uint32 {
			_, l, c, ok := e.cell()
			if !ok {
				return elementGone
			}
			return e.putElements(a, l.HeadersOf(c, role))
		})
	}

	tableSet[kGrid] = w32.NewVtable(qi, ar, rl,
		m((*elem).gridItem),
		number(func(e *elem) (int32, bool) { return int32(e.b.layout(e.nodeID()).Rows), true }),
		number(func(e *elem) (int32, bool) { return int32(e.b.layout(e.nodeID()).Cols), true }))
	tableSet[kGridItem] = w32.NewVtable(qi, ar, rl,
		place(func(c a11ytree.Cell) int { return c.Row }),
		place(func(c a11ytree.Cell) int { return c.Col }),
		place(func(c a11ytree.Cell) int { return c.RowSpan }),
		place(func(c a11ytree.Cell) int { return c.ColSpan }),
		out(func(e *elem, a uintptr) uint32 {
			table, _, _, ok := e.cell()
			if !ok {
				return elementGone
			}
			if t := e.b.acquire(table); t != nil {
				w32.Store(a, t.slot(kSimple))
			}
			return sOK
		}))
	tableSet[kTable] = w32.NewVtable(qi, ar, rl,
		headers(a11y.RoleRowHeader),
		headers(a11y.RoleColumnHeader),
		m(func(e *elem, a, _, _ uintptr) uint32 { return putI32(a, 0) })) // RowOrColumnMajor_RowMajor
	tableSet[kTableItem] = w32.NewVtable(qi, ar, rl,
		headersOf(a11y.RoleRowHeader),
		headersOf(a11y.RoleColumnHeader))

	rangeTable()
	tableSet[kText] = w32.NewVtable(qi, ar, rl,
		out(func(e *elem, a uintptr) uint32 { // GetSelection
			n, ok := e.node()
			if !ok {
				return elementGone
			}
			from, to := n.SelectionStart, n.SelectionEnd
			return e.putRange(a, textSpan{min(from, to), max(from, to)}.within([]rune(n.Text)))
		}),
		out(func(e *elem, a uintptr) uint32 { // GetVisibleRanges
			n, ok := e.node()
			if !ok {
				return elementGone
			}
			return e.putRange(a, textSpan{0, len([]rune(n.Text))})
		}),
		m(func(e *elem, _, a, _ uintptr) uint32 { // RangeFromChild: a field has no children
			if a != 0 {
				w32.Store(a, uintptr(0))
			}
			return eInvalidArg
		}),
		rangeFromPoint(m),
		out(func(e *elem, a uintptr) uint32 { // DocumentRange
			n, ok := e.node()
			if !ok {
				return elementGone
			}
			return putNewRange(a, e.b, e.nodeID(), textSpan{0, len([]rune(n.Text))})
		}),
		m(func(e *elem, a, _, _ uintptr) uint32 { return putI32(a, 1) })) // SupportedTextSelection_Single
}

// layout returns a table's rows and cells, read once until the application
// reports a change.
func (b *Bridge) layout(table a11y.NodeID) *a11ytree.Layout {
	reg.Lock()
	l := b.layouts[table]
	reg.Unlock()
	if l != nil {
		return l
	}
	l = a11ytree.Of(b.p, table)
	reg.Lock()
	defer reg.Unlock()
	if b.layouts == nil {
		b.layouts = map[a11y.NodeID]*a11ytree.Layout{}
	}
	b.layouts[table] = l
	return l
}

func (b *Bridge) dropLayouts() {
	reg.Lock()
	defer reg.Unlock()
	b.layouts = nil
}

// cell is the element's place in its table.
func (e *elem) cell() (a11y.NodeID, *a11ytree.Layout, a11ytree.Cell, bool) {
	if e.b.isClosed() {
		return 0, nil, a11ytree.Cell{}, false
	}
	table, ok := a11ytree.TableOf(e.b.p, e.nodeID())
	if !ok {
		return 0, nil, a11ytree.Cell{}, false
	}
	l := e.b.layout(table)
	c, ok := l.Cell(e.nodeID())
	return table, l, c, ok
}

// gridItem is IGridProvider::GetItem; a cell the application keeps out of the
// tree is no element.
func (e *elem) gridItem(row, col, out uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	if _, ok := e.node(); !ok {
		return elementGone
	}
	l := e.b.layout(e.nodeID())
	r, c := int(int32(row)), int(int32(col))
	if r < 0 || c < 0 || r >= l.Rows || c >= l.Cols {
		return eInvalidArg
	}
	if id := l.CellAt(r, c); id != 0 {
		if t := e.b.acquire(id); t != nil {
			w32.Store(out, t.slot(kSimple))
		}
	}
	return sOK
}

// putElements answers a SAFEARRAY of element providers.
func (e *elem) putElements(out uintptr, ids []a11y.NodeID) uint32 {
	var held []*elem
	var ptrs []uintptr
	for _, id := range ids {
		if t := e.b.acquire(id); t != nil {
			held = append(held, t)
			ptrs = append(ptrs, t.slot(kSimple))
		}
	}
	psa := w32.NewSafeArrayUnknown(ptrs)
	if psa == 0 {
		for _, t := range held {
			t.release()
		}
		return eFail
	}
	w32.Store(out, psa)
	return sOK
}
