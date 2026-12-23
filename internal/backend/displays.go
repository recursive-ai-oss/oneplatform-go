package backend

import (
	"cmp"
	"slices"
)

// DisplayWatch tells a change of the monitors from the other news a window
// system sends along the same way. It is for the backend's loop thread.
type DisplayWatch struct{ seen []Display }

// Changed remembers the monitors and reports whether one was added, removed,
// moved, resized or rescaled, or another became the primary, since the last
// call. The order of the list and the work areas, which panels and docks
// change, do not count. The first call, on a new watch, gives the monitors to
// compare with: its answer means nothing.
func (w *DisplayWatch) Changed(now []Display) bool {
	next := slices.Clone(now)
	for i := range next {
		next[i].WorkArea = next[i].Bounds
	}
	slices.SortFunc(next, func(a, b Display) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Bounds.X, b.Bounds.X), cmp.Compare(a.Bounds.Y, b.Bounds.Y))
	})
	changed := !slices.Equal(w.seen, next)
	w.seen = next
	return changed
}
