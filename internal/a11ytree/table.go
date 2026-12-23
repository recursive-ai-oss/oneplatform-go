// Package a11ytree answers what the bridges ask of an accessibility tree that
// takes more than one node: the places of a table's cells, what is selected in
// a container and which nodes point at a node.
package a11ytree

import "recursiveai.org/go/oneplatform/a11y"

// Tables are read from the structure: a table's rows are its row descendants
// outside any nested table, a row's cells are its cell children, and a cell's
// place is its position among them unless the node's Table says otherwise.

const (
	maxTableDepth = 64      // levels between a table and its rows or cells
	maxHeaders    = 2000    // headers listed for a table
	maxTableIndex = 1 << 30 // largest row or column an application can name
)

func IsCell(r a11y.Role) bool {
	return r == a11y.RoleCell || r == a11y.RoleColumnHeader || r == a11y.RoleRowHeader
}

// Cell is a cell and its place, rows and columns counted from 0.
type Cell struct {
	ID               a11y.NodeID
	Role             a11y.Role
	Row, Col         int
	RowSpan, ColSpan int // at least 1; 0 runs to the end until the layout is done
}

func (c *Cell) covers(row, col int) bool {
	return row >= c.Row && row-c.Row < c.RowSpan && col >= c.Col && col-c.Col < c.ColSpan
}

// Layout is a table's size and cells.
type Layout struct {
	Rows, Cols int
	Cells      []Cell // in reading order
	byID       map[a11y.NodeID]int
	byRow      map[int][]int // cells that start in a row
	spanning   []int         // cells that reach further rows
}

// tableIndex keeps a row or column the application names within bounds; a
// negative one is unknown.
func tableIndex(v, unknown int) int {
	if v < 0 {
		return unknown
	}
	return min(v, maxTableIndex)
}

// Of reads the layout of a table.
func Of(p a11y.Provider, table a11y.NodeID) *Layout {
	l := &Layout{byID: map[a11y.NodeID]int{}, byRow: map[int][]int{}}
	t, ok := p.Node(table)
	if !ok {
		return l
	}
	seen := map[a11y.NodeID]bool{table: true}
	position := 0
	var walk func(children []a11y.NodeID, depth int)
	walk = func(children []a11y.NodeID, depth int) {
		for _, id := range children {
			n, ok := p.Node(id)
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			switch {
			case n.Role == a11y.RoleRow:
				at := position
				if n.Table != nil {
					at = tableIndex(n.Table.RowIndex, at)
				}
				l.addRow(p, &n, at, seen)
				position = at + 1
			case n.Role != a11y.RoleTable && depth < maxTableDepth:
				walk(n.Children, depth+1)
			}
		}
	}
	walk(t.Children, 0)
	if t.Table != nil {
		l.Rows = tableIndex(t.Table.RowCount, l.Rows)
		l.Cols = tableIndex(t.Table.ColumnCount, l.Cols)
	}
	for i := range l.Cells {
		c := &l.Cells[i]
		if c.RowSpan == 0 {
			c.RowSpan = max(l.Rows-c.Row, 1)
		}
		if c.ColSpan == 0 {
			c.ColSpan = max(l.Cols-c.Col, 1)
		}
		if c.RowSpan > 1 {
			l.spanning = append(l.spanning, i)
		}
	}
	return l
}

func (l *Layout) addRow(p a11y.Provider, row *a11y.Node, at int, seen map[a11y.NodeID]bool) {
	l.Rows = max(l.Rows, at+1)
	col := 0
	for _, id := range row.Children {
		n, ok := p.Node(id)
		if !ok || seen[id] || !IsCell(n.Role) {
			continue
		}
		seen[id] = true
		c := Cell{ID: id, Role: n.Role, Row: at, Col: col, RowSpan: 1, ColSpan: 1}
		if t := n.Table; t != nil {
			c.Row = tableIndex(t.RowIndex, c.Row)
			c.Col = tableIndex(t.ColumnIndex, c.Col)
			c.RowSpan = tableIndex(t.RowSpan, 1)
			c.ColSpan = tableIndex(t.ColumnSpan, 1)
		}
		col = c.Col + max(c.ColSpan, 1)
		l.Rows = max(l.Rows, c.Row+max(c.RowSpan, 1))
		l.Cols = max(l.Cols, col)
		l.byID[id] = len(l.Cells)
		l.byRow[c.Row] = append(l.byRow[c.Row], len(l.Cells))
		l.Cells = append(l.Cells, c)
	}
}

// cellAt returns the cell that covers a place, 0 when the tree holds none.
func (l *Layout) CellAt(row, col int) a11y.NodeID {
	for _, list := range [][]int{l.byRow[row], l.spanning} {
		for _, i := range list {
			if l.Cells[i].covers(row, col) {
				return l.Cells[i].ID
			}
		}
	}
	return 0
}

func (l *Layout) Cell(id a11y.NodeID) (Cell, bool) {
	i, ok := l.byID[id]
	if !ok {
		return Cell{}, false
	}
	return l.Cells[i], true
}

// headers lists the column headers of the first row, or the row headers.
func (l *Layout) Headers(role a11y.Role) []a11y.NodeID {
	var out []a11y.NodeID
	for _, c := range l.Cells {
		if c.Role == role && (role != a11y.RoleColumnHeader || c.Row == l.Cells[0].Row) && len(out) < maxHeaders {
			out = append(out, c.ID)
		}
	}
	return out
}

// headersOf lists the column headers over a cell or the row headers beside it.
func (l *Layout) HeadersOf(cell Cell, role a11y.Role) []a11y.NodeID {
	var out []a11y.NodeID
	for _, id := range l.Headers(role) {
		h := l.Cells[l.byID[id]]
		if h.ID == cell.ID {
			continue
		}
		if role == a11y.RoleColumnHeader && h.Col < cell.Col+cell.ColSpan && cell.Col < h.Col+h.ColSpan ||
			role == a11y.RoleRowHeader && h.Row < cell.Row+cell.RowSpan && cell.Row < h.Row+h.RowSpan {
			out = append(out, id)
		}
	}
	return out
}

// tableOf returns the table a cell is in.
func TableOf(p a11y.Provider, cell a11y.NodeID) (a11y.NodeID, bool) {
	n, ok := p.Node(cell)
	for range maxTableDepth {
		if !ok || n.Parent == 0 {
			break
		}
		id := n.Parent
		if n, ok = p.Node(id); ok && n.Role == a11y.RoleTable {
			return id, true
		}
	}
	return 0, false
}
