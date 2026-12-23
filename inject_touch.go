package oneplatform

// maxGestureSteps bounds the moves of one injected gesture: far more than a
// screen reports in a gesture, and few enough to build at once.
const maxGestureSteps = 1000

// TouchTap puts contact id down at x, y in the window's content area and lifts
// it there.
func (j *Injector) TouchTap(win *Window, id int, x, y float32) {
	j.TouchDown(win, id, x, y)
	j.TouchUp(win, id, x, y)
}

// TouchSwipe puts contact id down at fromX, fromY, moves it to toX, toY in
// steps equal moves and lifts it there: a swipe or a drag. steps below 1
// counts as 1 and above 1000 as 1000. The events are posted at once, with no
// time between them.
func (j *Injector) TouchSwipe(win *Window, id int, fromX, fromY, toX, toY float32, steps int) {
	steps = min(max(steps, 1), maxGestureSteps)
	j.TouchDown(win, id, fromX, fromY)
	for i := 1; i <= steps; i++ {
		j.TouchMove(win, id, between(fromX, toX, i, steps), between(fromY, toY, i, steps))
	}
	j.TouchUp(win, id, toX, toY)
}

// TouchPinch pinches with two fingers on a touch screen: contacts 0 and 1 go
// down on a horizontal line through centerX, centerY, startDistance apart, move
// in steps equal moves until they are endDistance apart, and lift. A larger
// endDistance spreads them. steps is bounded as in [Injector.TouchSwipe]. For
// the pinch of a touchpad, see [Injector.Pinch].
func (j *Injector) TouchPinch(win *Window, centerX, centerY, startDistance, endDistance float32, steps int) {
	steps = min(max(steps, 1), maxGestureSteps)
	left, right := centerX-startDistance/2, centerX+startDistance/2
	j.TouchDown(win, 0, left, centerY)
	j.TouchDown(win, 1, right, centerY)
	for i := 1; i <= steps; i++ {
		half := between(startDistance, endDistance, i, steps) / 2
		left, right = centerX-half, centerX+half
		j.TouchMove(win, 0, left, centerY)
		j.TouchMove(win, 1, right, centerY)
	}
	j.TouchUp(win, 0, left, centerY)
	j.TouchUp(win, 1, right, centerY)
}

// between is the point i of n equal steps from a to b.
func between(a, b float32, i, n int) float32 { return a + (b-a)*float32(i)/float32(n) }
