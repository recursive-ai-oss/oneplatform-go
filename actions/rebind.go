package actions

import (
	"fmt"
	"slices"

	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

// padPushThreshold is how far a pad axis must move for a rebinding capture to
// take it, so a resting stick's drift is not captured.
const padPushThreshold = 0.5

// sourcesOf lists the sources a binding is tested by when looking for
// conflicts: its non-empty parts, or for a stick its two axes.
func sourcesOf(b Binding) []Source {
	if b.shape == ShapeStick {
		x := gamepad.Axis(b.parts[0].code)
		return []Source{PadAxis(x, 1), PadAxis(x+1, 1)}
	}
	var out []Source
	for i := 0; i < b.PartCount(); i++ {
		if !b.parts[i].IsNone() {
			out = append(out, b.parts[i])
		}
	}
	return out
}

// conflicts returns the other actions in the same context that use any of
// srcs, in declaration order.
func (m *Map) conflicts(a *Action, srcs []Source) []string {
	var out []string
	for _, o := range a.ctx.actions {
		if o == a {
			continue
		}
		if slices.ContainsFunc(o.bindings, func(b Binding) bool {
			return slices.ContainsFunc(srcs, b.Uses)
		}) {
			out = append(out, o.name)
		}
	}
	return out
}

// FindConflicts returns the other actions in the same context that use s.
// action is the action being bound and is excluded.
func (m *Map) FindConflicts(action string, s Source) ([]string, error) {
	a, err := m.Action(action)
	if err != nil {
		return nil, err
	}
	if s.IsNone() {
		return nil, nil
	}
	return m.conflicts(a, []Source{s}), nil
}

// SetBinding replaces one binding slot. slot is the slot's index, or the
// binding count to add one. The binding's shape must suit the action's kind.
// It returns the conflicting actions found before the policy was applied.
func (m *Map) SetBinding(action string, slot int, b Binding, policy ConflictPolicy) ([]string, error) {
	a, err := m.Action(action)
	if err != nil {
		return nil, err
	}
	if slot < 0 || slot > len(a.bindings) {
		return nil, fmt.Errorf("%w: %q has %d bindings, slot %d", ErrBadSlot, action, len(a.bindings), slot)
	}
	if !shapeFits(a.kind, b) {
		return nil, fmt.Errorf("%w: %s action %q with %s", ErrWrongShape, a.kind, action, b)
	}
	if slot == len(a.bindings) && slot >= MaxBindings {
		return nil, fmt.Errorf("%w: %q", ErrTooMany, action)
	}
	srcs := sourcesOf(b)
	found := m.conflicts(a, srcs)
	if policy == Replace {
		for _, name := range found {
			m.takeAway(m.byName[name], srcs)
		}
	}
	if slot == len(a.bindings) {
		a.bindings = append(a.bindings, b)
	} else {
		a.bindings[slot] = b
	}
	m.version++
	return found, nil
}

// takeAway removes srcs from o's bindings: single-source and stick bindings
// that read them go, composite bindings have the matching parts emptied and go
// when nothing is left.
func (m *Map) takeAway(o *Action, srcs []Source) {
	out := o.bindings[:0:0]
	for _, b := range o.bindings {
		if !slices.ContainsFunc(srcs, b.Uses) {
			out = append(out, b)
			continue
		}
		if b.shape == ShapePair || b.shape == ShapeQuad {
			for i := 0; i < b.PartCount(); i++ {
				if slices.Contains(srcs, b.parts[i]) {
					b.parts[i] = Source{}
				}
			}
			if !b.IsEmpty() {
				out = append(out, b)
			}
		}
	}
	o.bindings = out
}

// RemoveBinding removes one binding slot.
func (m *Map) RemoveBinding(action string, slot int) error {
	a, err := m.Action(action)
	if err != nil {
		return err
	}
	if slot < 0 || slot >= len(a.bindings) {
		return fmt.Errorf("%w: %q has %d bindings, slot %d", ErrBadSlot, action, len(a.bindings), slot)
	}
	a.bindings = slices.Delete(a.bindings, slot, slot+1)
	m.version++
	return nil
}

// ResetBindings puts one action back to the declared bindings.
func (m *Map) ResetBindings(action string) error {
	a, err := m.Action(action)
	if err != nil {
		return err
	}
	a.bindings = slices.Clone(a.defaults)
	m.version++
	return nil
}

// ResetAll puts every action back to the declared bindings.
func (m *Map) ResetAll() {
	for _, a := range m.actions {
		a.bindings = slices.Clone(a.defaults)
	}
	m.version++
}

// RebindRequest is a rebinding waiting for the player's next input.
type RebindRequest struct {
	// Action is the action name.
	Action string
	// Slot is the slot being replaced (the binding count to add one).
	Slot int
	// Part is which source of a composite binding is being replaced.
	Part int
}

// RebindResult is the outcome of a rebinding capture.
type RebindResult struct {
	// Action is the action name.
	Action string
	// Slot is the binding slot that changed.
	Slot int
	// Source is the captured source, or the empty source when cancelled.
	Source Source
	// Cancelled is true when the player cancelled (Escape) and nothing
	// changed.
	Cancelled bool
	// Conflicts are the other actions in the same context that already used
	// the source, before the policy was applied.
	Conflicts []string
}

// Rebinding returns the pending rebinding capture, if any.
func (m *Map) Rebinding() (RebindRequest, bool) {
	if m.rebind == nil {
		return RebindRequest{}, false
	}
	return *m.rebind, true
}

// BeginRebind waits for the player's next key, mouse button, pad button, pad
// axis push or wheel turn and puts it into a binding slot. Escape cancels.
// While waiting, [Map.Observe] swallows input events so the UI does not act on
// them; progress and the result come through [Map.OnRebind]. slot is the slot
// to replace, or the binding count to add one. part says which source of a
// pair or quad to replace: 0 to 1 or 0 to 3 (left, right, up, down).
func (m *Map) BeginRebind(action string, slot, part int, policy ConflictPolicy) error {
	a, err := m.Action(action)
	if err != nil {
		return err
	}
	if slot < 0 || slot > len(a.bindings) {
		return fmt.Errorf("%w: %q has %d bindings, slot %d", ErrBadSlot, action, len(a.bindings), slot)
	}
	n := 1
	if slot < len(a.bindings) {
		n = a.bindings[slot].PartCount()
	}
	if part < 0 || part >= n {
		return fmt.Errorf("%w: part %d of slot %d of %q", ErrBadSlot, part, slot, action)
	}
	m.rebind = &RebindRequest{Action: action, Slot: slot, Part: part}
	m.policy = policy
	return nil
}

// CancelRebind stops a pending capture without changing anything.
func (m *Map) CancelRebind() { m.rebind = nil }

// captureRebind feeds an event to the pending capture and reports whether the
// capture swallowed it. Pad connections are never swallowed.
func (m *Map) captureRebind(e Event) bool {
	var src Source
	switch e.Kind {
	case EventKey:
		if !e.Down {
			return true
		}
		if e.Key == keys.KeyEscape {
			m.finishRebind(Source{}, true)
			return true
		}
		src = Key(e.Key)
	case EventMouseButton:
		if !e.Down {
			return true
		}
		src = Mouse(e.Mouse)
	case EventWheel:
		switch {
		case e.DY != 0:
			src = Wheel(sign(e.DY), false)
		case e.DX != 0:
			src = Wheel(sign(e.DX), true)
		default:
			return true
		}
	case EventPadButton:
		if !e.Down {
			return true
		}
		src = Pad(e.Button)
	case EventPadAxis:
		v := finite(e.Value)
		if v > -padPushThreshold && v < padPushThreshold {
			return true
		}
		if e.Axis.IsTrigger() && v < 0 {
			return true
		}
		src = PadAxis(e.Axis, sign(v))
	case EventTouch:
		return true
	default:
		return false
	}
	if src.IsNone() {
		return true
	}
	m.finishRebind(src, false)
	return true
}

func sign(v float64) int {
	if v < 0 {
		return -1
	}
	return 1
}

// finishRebind applies a captured source (or a cancel) to the pending
// request. A source that would give the slot a shape its action cannot take
// is ignored and the capture keeps waiting.
func (m *Map) finishRebind(src Source, cancelled bool) {
	rq := *m.rebind
	a := m.byName[rq.Action]
	if cancelled || a == nil {
		m.rebind = nil
		m.notifyRebind(RebindResult{Action: rq.Action, Slot: rq.Slot, Cancelled: true})
		return
	}
	var nb Binding
	if rq.Slot < len(a.bindings) {
		nb = a.bindings[rq.Slot].With(rq.Part, src)
	} else {
		nb = Single(src)
	}
	if !shapeFits(a.kind, nb) {
		return
	}
	policy := m.policy
	m.rebind = nil
	// Conflicts are those of the captured source alone, not of a whole
	// composite: the player pressed one control. They are read before the
	// policy takes the source away.
	conflicts := m.conflicts(a, []Source{src})
	if _, err := m.SetBinding(rq.Action, rq.Slot, nb, policy); err != nil {
		m.notifyRebind(RebindResult{Action: rq.Action, Slot: rq.Slot, Cancelled: true})
		return
	}
	m.notifyRebind(RebindResult{Action: rq.Action, Slot: rq.Slot, Source: src, Conflicts: conflicts})
}

func (m *Map) notifyRebind(r RebindResult) {
	if m.OnRebind != nil {
		m.OnRebind(r)
	}
}
