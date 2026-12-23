// Package macgesture folds the two streams AppKit sends for two fingers on a
// touchpad, magnify and rotate, into one pinch.
package macgesture

import (
	"math"

	"recursiveai.org/go/oneplatform/event"
)

// The bits of NSEventPhase (NSEvent.h).
const (
	Began     = 1 << 0
	Changed   = 1 << 2
	Ended     = 1 << 3
	Cancelled = 1 << 4
)

// Stream is one of the two streams.
type Stream int

// The streams.
const (
	Magnify Stream = iota
	Rotate
)

// Pinch is the state of one window's pinch. The zero value has none.
type Pinch struct {
	open            [2]bool
	scale, rotation float64
}

// Step is one event of a pinch: Scale and Rotation (degrees clockwise) are
// totals since it began.
type Step struct {
	Phase           event.GesturePhase
	Scale, Rotation float32
}

// Take reads one NSEvent of a stream: its phase and its magnification, or its
// rotation in degrees counterclockwise. The pinch ends when both streams have;
// an event of a stream that did not begin is dropped, and a stream that begins
// again cancels the pinch that was open.
func (p *Pinch) Take(s Stream, phase uint, delta float64) (steps []Step) {
	if math.IsNaN(delta) || math.IsInf(delta, 0) || s != Magnify && s != Rotate {
		delta, s = 0, s&1
	}
	add := func(ph event.GesturePhase) {
		steps = append(steps, Step{ph, float32(p.scale), float32(p.rotation)})
	}
	apply := func() bool {
		if delta == 0 {
			return false
		}
		if s == Magnify {
			p.scale = min(max(p.scale*(1+delta), 0.01), 100)
		} else {
			p.rotation = math.Mod(p.rotation-delta, 36000)
		}
		return true
	}
	switch {
	case phase&Began != 0:
		if p.open[s] {
			add(event.GestureCancel)
			p.open = [2]bool{}
		}
		if p.open == ([2]bool{}) {
			p.scale, p.rotation = 1, 0
			add(event.GestureBegin)
		}
		p.open[s] = true
		if apply() {
			add(event.GestureUpdate)
		}
	case !p.open[s]:
	case phase&Cancelled != 0:
		p.open = [2]bool{}
		add(event.GestureCancel)
	case phase&Ended != 0:
		changed := apply()
		p.open[s] = false
		if p.open == ([2]bool{}) {
			add(event.GestureEnd)
		} else if changed {
			add(event.GestureUpdate)
		}
	case phase&Changed != 0:
		if apply() {
			add(event.GestureUpdate)
		}
	}
	return steps
}
