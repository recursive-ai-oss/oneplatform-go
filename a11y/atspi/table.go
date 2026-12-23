package atspi

import (
	"slices"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
)

// The Table and TableCell interfaces (AT-SPI2 Table.xml and TableCell.xml),
// computed from the tree: a table's rows are its row descendants outside any
// nested table, a row's cells are its cell children, and a cell's place and
// spans are its position among them unless the node's Table says otherwise.
// Cells are indexed row by row.

const (
	ifTable     = "org.a11y.atspi.Table"
	ifTableCell = "org.a11y.atspi.TableCell"
)

// layout returns a table's rows and cells, read once until the application
// reports a change.
func (b *Bridge) layout(table a11y.NodeID) *a11ytree.Layout {
	b.mu.Lock()
	l, gen := b.layouts[table], b.gen
	b.mu.Unlock()
	if l != nil {
		return l
	}
	l = a11ytree.Of(b.prov, table)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen == gen {
		if b.layouts == nil {
			b.layouts = map[a11y.NodeID]*a11ytree.Layout{}
		}
		b.layouts[table] = l
	}
	return l
}

func (b *Bridge) tableIface(id a11y.NodeID) dbus.Interface {
	node := func() (a11y.Node, error) {
		n, ok := b.prov.Node(id)
		if !ok || n.Role != a11y.RoleTable {
			return n, errGone(id)
		}
		return n, nil
	}
	prop := func(f func(n *a11y.Node, l *a11ytree.Layout) any) func() (any, error) {
		return func() (any, error) {
			n, err := node()
			if err != nil {
				return nil, err
			}
			return f(&n, b.layout(id)), nil
		}
	}
	// method reads count integer arguments and answers from the layout.
	method := func(name string, in, out []dbus.Arg, f func(l *a11ytree.Layout, v []int) ([]any, error)) dbus.Method {
		return dbus.Method{Name: name, In: in, Out: out, Handler: func(c *dbus.Message) ([]any, error) {
			v := make([]int, len(in))
			var a, z int32
			var err error
			switch len(in) {
			case 1:
				if err = c.Store(&a); err == nil {
					v[0] = int(a)
				}
			case 2:
				if err = c.Store(&a, &z); err == nil {
					v[0], v[1] = int(a), int(z)
				}
			}
			if err != nil {
				return nil, badArg("%s: %v", c.Member, err)
			}
			if _, err := node(); err != nil {
				return nil, err
			}
			return f(b.layout(id), v)
		}}
	}
	rc := []dbus.Arg{arg("row", "i"), arg("column", "i")}
	inside := func(l *a11ytree.Layout, row, col int) error {
		if row < 0 || col < 0 || row >= l.Rows || col >= l.Cols {
			return badArg("cell %d,%d is outside the table", row, col)
		}
		return nil
	}
	// at answers from the cell that covers a place.
	at := func(name string, out string, f func(l *a11ytree.Layout, c a11ytree.Cell, row, col int) any) dbus.Method {
		return method(name, rc, []dbus.Arg{arg("", out)}, func(l *a11ytree.Layout, v []int) ([]any, error) {
			if err := inside(l, v[0], v[1]); err != nil {
				return nil, err
			}
			c, ok := l.Cell(l.CellAt(v[0], v[1]))
			if !ok {
				// A row the application keeps out of the tree.
				c = a11ytree.Cell{Row: v[0], Col: v[1], RowSpan: 1, ColSpan: 1}
			}
			return []any{f(l, c, v[0], v[1])}, nil
		})
	}
	byIndex := func(name string, f func(l *a11ytree.Layout, row, col int) []any, out []dbus.Arg) dbus.Method {
		return method(name, []dbus.Arg{arg("index", "i")}, out, func(l *a11ytree.Layout, v []int) ([]any, error) {
			if v[0] < 0 || l.Cols == 0 || v[0]/l.Cols >= l.Rows {
				return nil, badArg("cell index %d is outside the table", v[0])
			}
			return f(l, v[0]/l.Cols, v[0]%l.Cols), nil
		})
	}
	header := func(name string, role a11y.Role, column bool) dbus.Method {
		return method(name, []dbus.Arg{arg("index", "i")}, []dbus.Arg{arg("", "(so)")}, func(l *a11ytree.Layout, v []int) ([]any, error) {
			return []any{b.refOf(headerAt(l, role, column, v[0])).wire()}, nil
		})
	}
	description := func(name string, role a11y.Role, column bool) dbus.Method {
		return method(name, []dbus.Arg{arg("index", "i")}, []dbus.Arg{arg("", "s")}, func(l *a11ytree.Layout, v []int) ([]any, error) {
			h, _ := b.prov.Node(headerAt(l, role, column, v[0]))
			return []any{h.Name}, nil
		})
	}
	none := func(string) []any { return []any{[]int32{}} }
	fixed := func(name string, in []dbus.Arg, out dbus.Arg, v []any) dbus.Method {
		return method(name, in, []dbus.Arg{out}, func(*a11ytree.Layout, []int) ([]any, error) { return v, nil })
	}
	index := []dbus.Arg{arg("index", "i")}
	yesNo := arg("", "b")
	return dbus.Interface{
		Name: ifTable,
		Properties: []dbus.Property{
			{Name: "NRows", Signature: "i", Get: prop(func(_ *a11y.Node, l *a11ytree.Layout) any { return int32(l.Rows) })},
			{Name: "NColumns", Signature: "i", Get: prop(func(_ *a11y.Node, l *a11ytree.Layout) any { return int32(l.Cols) })},
			// HTML-AAM: a caption labels its table.
			{Name: "Caption", Signature: "(so)", Get: prop(func(n *a11y.Node, _ *a11ytree.Layout) any {
				if t := a11ytree.Targets(n, a11y.RelationLabelledBy); len(t) > 0 {
					return b.refOf(t[0]).wire()
				}
				return nullRef.wire()
			})},
			{Name: "Summary", Signature: "(so)", Get: prop(func(*a11y.Node, *a11ytree.Layout) any { return nullRef.wire() })},
			{Name: "NSelectedRows", Signature: "i", Get: prop(func(*a11y.Node, *a11ytree.Layout) any { return int32(len(b.selectedRows(id))) })},
			{Name: "NSelectedColumns", Signature: "i", Get: prop(func(*a11y.Node, *a11ytree.Layout) any { return int32(0) })},
		},
		Methods: []dbus.Method{
			at("GetAccessibleAt", "(so)", func(_ *a11ytree.Layout, c a11ytree.Cell, _, _ int) any { return b.refOf(c.ID).wire() }),
			at("GetIndexAt", "i", func(l *a11ytree.Layout, _ a11ytree.Cell, row, col int) any { return int32(row*l.Cols + col) }),
			at("GetRowExtentAt", "i", func(_ *a11ytree.Layout, c a11ytree.Cell, _, _ int) any { return int32(c.RowSpan) }),
			at("GetColumnExtentAt", "i", func(_ *a11ytree.Layout, c a11ytree.Cell, _, _ int) any { return int32(c.ColSpan) }),
			byIndex("GetRowAtIndex", func(_ *a11ytree.Layout, row, _ int) []any { return []any{int32(row)} }, []dbus.Arg{arg("", "i")}),
			byIndex("GetColumnAtIndex", func(_ *a11ytree.Layout, _, col int) []any { return []any{int32(col)} }, []dbus.Arg{arg("", "i")}),
			byIndex("GetRowColumnExtentsAtIndex", func(l *a11ytree.Layout, row, col int) []any {
				c, ok := l.Cell(l.CellAt(row, col))
				if !ok {
					return []any{false, int32(row), int32(col), int32(1), int32(1), false}
				}
				n, _ := b.prov.Node(c.ID)
				return []any{true, int32(c.Row), int32(c.Col), int32(c.RowSpan), int32(c.ColSpan), a11ytree.Picked(&n)}
			}, []dbus.Arg{arg("success", "b"), arg("row", "i"), arg("col", "i"), arg("row_extents", "i"), arg("col_extents", "i"), arg("is_selected", "b")}),
			header("GetRowHeader", a11y.RoleRowHeader, false),
			header("GetColumnHeader", a11y.RoleColumnHeader, true),
			description("GetRowDescription", a11y.RoleRowHeader, false),
			description("GetColumnDescription", a11y.RoleColumnHeader, true),
			method("GetSelectedRows", nil, []dbus.Arg{arg("", "ai")}, func(*a11ytree.Layout, []int) ([]any, error) {
				return []any{b.selectedRows(id)}, nil
			}),
			method("GetSelectedColumns", nil, []dbus.Arg{arg("", "ai")}, func(*a11ytree.Layout, []int) ([]any, error) {
				return none(""), nil
			}),
			method("IsRowSelected", []dbus.Arg{arg("row", "i")}, []dbus.Arg{yesNo}, func(_ *a11ytree.Layout, v []int) ([]any, error) {
				return []any{slices.Contains(b.selectedRows(id), int32(v[0]))}, nil
			}),
			fixed("IsColumnSelected", []dbus.Arg{arg("column", "i")}, yesNo, []any{false}),
			method("IsSelected", rc, []dbus.Arg{yesNo}, func(l *a11ytree.Layout, v []int) ([]any, error) {
				n, _ := b.prov.Node(l.CellAt(v[0], v[1]))
				return []any{a11ytree.Picked(&n) || slices.Contains(b.selectedRows(id), int32(v[0]))}, nil
			}),
			fixed("AddRowSelection", index, yesNo, []any{false}),
			fixed("AddColumnSelection", index, yesNo, []any{false}),
			fixed("RemoveRowSelection", index, yesNo, []any{false}),
			fixed("RemoveColumnSelection", index, yesNo, []any{false}),
		},
	}
}

// headerAt returns the header of a row or column, 0 when it has none.
func headerAt(l *a11ytree.Layout, role a11y.Role, column bool, i int) a11y.NodeID {
	for _, h := range l.Headers(role) {
		c, _ := l.Cell(h)
		if column && i >= c.Col && i < c.Col+c.ColSpan || !column && i >= c.Row && i < c.Row+c.RowSpan {
			return h
		}
	}
	return 0
}

// selectedRows lists the numbers of a table's selected rows.
func (b *Bridge) selectedRows(table a11y.NodeID) []int32 {
	out := []int32{}
	l := b.layout(table)
	for _, id := range a11ytree.Selected(b.prov, table) {
		n, ok := b.prov.Node(id)
		if !ok || n.Role != a11y.RoleRow {
			continue
		}
		for _, c := range n.Children {
			if cell, ok := l.Cell(c); ok {
				out = append(out, int32(cell.Row))
				break
			}
		}
	}
	return out
}

func (b *Bridge) cellIface(id a11y.NodeID) dbus.Interface {
	pos := func() (a11y.NodeID, *a11ytree.Layout, a11ytree.Cell, error) {
		t, ok := a11ytree.TableOf(b.prov, id)
		if ok {
			l := b.layout(t)
			if c, ok := l.Cell(id); ok {
				return t, l, c, nil
			}
		}
		return 0, nil, a11ytree.Cell{}, errGone(id)
	}
	span := func(f func(c a11ytree.Cell) int) func() (any, error) {
		return func() (any, error) {
			_, _, c, err := pos()
			return int32(f(c)), err
		}
	}
	headers := func(name string, role a11y.Role) dbus.Method {
		return dbus.Method{Name: name, Out: []dbus.Arg{arg("", "a(so)")}, Handler: func(*dbus.Message) ([]any, error) {
			_, l, c, err := pos()
			if err != nil {
				return nil, err
			}
			var out []ref
			for _, h := range l.HeadersOf(c, role) {
				out = append(out, b.refOf(h))
			}
			return []any{refs(out)}, nil
		}}
	}
	return dbus.Interface{
		Name: ifTableCell,
		Properties: []dbus.Property{
			{Name: "RowSpan", Signature: "i", Get: span(func(c a11ytree.Cell) int { return c.RowSpan })},
			{Name: "ColumnSpan", Signature: "i", Get: span(func(c a11ytree.Cell) int { return c.ColSpan })},
			{Name: "Position", Signature: "(ii)", Get: func() (any, error) {
				_, _, c, err := pos()
				return dbus.Struct{int32(c.Row), int32(c.Col)}, err
			}},
			{Name: "Table", Signature: "(so)", Get: func() (any, error) {
				t, _, _, err := pos()
				if err != nil {
					return nil, err
				}
				return b.refOf(t).wire(), nil
			}},
		},
		Methods: []dbus.Method{
			{Name: "GetRowColumnSpan", Out: []dbus.Arg{arg("", "b"), arg("row", "i"), arg("col", "i"), arg("row_extents", "i"), arg("col_extents", "i")}, Handler: func(*dbus.Message) ([]any, error) {
				_, _, c, err := pos()
				if err != nil {
					return nil, err
				}
				return []any{true, int32(c.Row), int32(c.Col), int32(c.RowSpan), int32(c.ColSpan)}, nil
			}},
			headers("GetRowHeaderCells", a11y.RoleRowHeader),
			headers("GetColumnHeaderCells", a11y.RoleColumnHeader),
		},
	}
}
