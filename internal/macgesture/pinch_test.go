package macgesture

import (
	"math"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

func TestMagnifyAndRotateAreOnePinch(t *testing.T) {
	var p Pinch
	var got []Step
	for _, e := range []struct {
		s     Stream
		phase uint
		delta float64
	}{
		{Magnify, Changed, 1}, // nothing began
		{Magnify, Began, 0},
		{Rotate, Began, 0},
		{Magnify, Changed, 0.5},
		{Rotate, Changed, -10},
		{Magnify, Ended, 0},
		{Magnify, Changed, 1}, // ended
		{Magnify, Changed, math.NaN()},
		{Rotate, Ended, 0},
	} {
		got = append(got, p.Take(e.s, e.phase, e.delta)...)
	}
	want := []Step{{event.GestureBegin, 1, 0}, {event.GestureUpdate, 1.5, 0}, {event.GestureUpdate, 1.5, 10},
		{event.GestureEnd, 1.5, 10}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestAPinchIsCancelled(t *testing.T) {
	var p Pinch
	p.Take(Magnify, Began, 0)
	if got := p.Take(Magnify, Began, 0); len(got) != 2 || got[0].Phase != event.GestureCancel || got[1].Phase != event.GestureBegin {
		t.Errorf("a second beginning: %v", got)
	}
	if got := p.Take(Magnify, Cancelled, 0); len(got) != 1 || got[0].Phase != event.GestureCancel {
		t.Errorf("cancel: %v", got)
	}
	if got := p.Take(Magnify, Ended, 0); got != nil {
		t.Errorf("after the cancel: %v", got)
	}
}
