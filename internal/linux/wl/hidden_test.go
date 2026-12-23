//go:build linux

package wl

import (
	"slices"
	"testing"
)

func TestHiddenWindowLosesThePointer(t *testing.T) {
	var got []PointerKind
	w := &Window{handler: func(e Event) {
		if p, ok := e.(PointerEvent); ok {
			got = append(got, p.Kind)
		}
	}}
	s := &Seat{d: &Display{}}
	s.ptrFocus = w
	w.hidden = true
	s.pointerHidden(w)
	s.pointerBack()
	if s.ptrFocus != nil {
		t.Fatal("a hidden window has the pointer")
	}
	w.hidden = false
	s.pointerBack()
	if s.ptrFocus != w || !slices.Equal(got, []PointerKind{PointerLeave, PointerEnter}) {
		t.Errorf("focus %p, events %v", s.ptrFocus, got)
	}
}
