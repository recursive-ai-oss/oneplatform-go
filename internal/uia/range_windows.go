//go:build windows

package uia

import (
	"math"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// textRange is the COM object for a span of a field's text
// (ITextRangeProvider). Its offsets are clamped to the text the provider has
// at each call. Its block holds the method table and the object's key.
type textRange struct {
	b    *Bridge
	id   a11y.NodeID
	mem  uintptr
	key  uintptr
	refs int32    // guarded by reg
	span textSpan // guarded by reg
}

var ranges map[uintptr]*textRange // guarded by reg

var rangeSet uintptr

var iidTextRange = w32.GUID{Data1: 0x5347AD7B, Data2: 0xC355, Data3: 0x46F8, Data4: [8]byte{0xAF, 0xF5, 0x90, 0x90, 0x33, 0x58, 0x2F, 0x63}}

// newRange returns a range holding one reference, or nil.
func newRange(b *Bridge, id a11y.NodeID, s textSpan) *textRange {
	mem := w32.AllocOS(16)
	if mem == 0 {
		return nil
	}
	reg.Lock()
	defer reg.Unlock()
	reg.next++
	r := &textRange{b: b, id: id, mem: mem, key: reg.next, refs: 1, span: s}
	if ranges == nil {
		ranges = map[uintptr]*textRange{}
	}
	ranges[r.key] = r
	w32.Store(mem, rangeSet)
	w32.Store(mem+8, r.key)
	return r
}

// findRange returns the range behind an interface pointer, nil for any other
// object.
func findRange(this uintptr) *textRange {
	if this == 0 || w32.Load[uintptr](this) != rangeSet {
		return nil
	}
	key := w32.Load[uintptr](this + 8)
	reg.Lock()
	defer reg.Unlock()
	return ranges[key]
}

func (r *textRange) addRef() int32 {
	reg.Lock()
	defer reg.Unlock()
	r.refs++
	return r.refs
}

func (r *textRange) release() int32 {
	reg.Lock()
	defer reg.Unlock()
	r.refs--
	if r.refs > 0 {
		return r.refs
	}
	delete(ranges, r.key)
	w32.FreeOS(r.mem)
	return 0
}

// read returns the field as it is now and the range inside its text.
func (r *textRange) read() (a11y.Node, []rune, textSpan, bool) {
	if r.b.isClosed() {
		return a11y.Node{}, nil, textSpan{}, false
	}
	n, ok := r.b.p.Node(r.id)
	if !ok || !hasTextPattern(&n) {
		return n, nil, textSpan{}, false
	}
	t := []rune(n.Text)
	reg.Lock()
	s := r.span.within(t)
	reg.Unlock()
	return n, t, s, true
}

func (r *textRange) set(s textSpan) {
	reg.Lock()
	defer reg.Unlock()
	r.span = s
}

func putNewRange(out uintptr, b *Bridge, id a11y.NodeID, s textSpan) uint32 {
	if out == 0 {
		return ePointer
	}
	r := newRange(b, id, s)
	if r == nil {
		return eFail
	}
	w32.Store(out, r.mem)
	return sOK
}

// putRange answers a SAFEARRAY of one range.
func (e *elem) putRange(out uintptr, s textSpan) uint32 {
	r := newRange(e.b, e.nodeID(), s)
	if r == nil {
		return eFail
	}
	psa := w32.NewSafeArrayUnknown([]uintptr{r.mem})
	if psa == 0 {
		r.release()
		return eFail
	}
	w32.Store(out, psa)
	return sOK
}

// rangeFromPoint is ITextProvider::RangeFromPoint: an empty range at the caret
// position nearest a screen point. UiaPoint is two doubles by value: a pointer
// to them on x64, and two floating-point registers on arm64, which needs the
// stub.
func rangeFromPoint(m func(func(e *elem, a, b, c uintptr) uint32) uintptr) uintptr {
	answer := func(e *elem, x, y float64, out uintptr) uint32 {
		if out == 0 {
			return ePointer
		}
		if math.IsNaN(x) || math.IsNaN(y) {
			return eInvalidArg
		}
		n, ok := e.node()
		if !ok {
			return elementGone
		}
		var at int
		if g, ok := e.b.geometry(); ok {
			at = a11ytree.CaretAt(&n, (x-g.x)/g.scale, (y-g.y)/g.scale)
		}
		return putNewRange(out, e.b, e.nodeID(), textSpan{at, at})
	}
	if w32.ARM64 {
		return w32.DoubleThunk(m(func(e *elem, x, y, out uintptr) uint32 {
			return answer(e, math.Float64frombits(uint64(x)), math.Float64frombits(uint64(y)), out)
		}), 2)
	}
	return m(func(e *elem, point, out, _ uintptr) uint32 {
		if point == 0 {
			return ePointer
		}
		p := w32.Load[[2]float64](point)
		return answer(e, p[0], p[1], out)
	})
}

// rangeTable builds ITextRangeProvider's method table.
func rangeTable() {
	qi := w32.Callback(func(this, riid, out, _ uintptr) uintptr {
		return guard(func() uint32 {
			if out == 0 || riid == 0 {
				return ePointer
			}
			w32.Store(out, uintptr(0))
			r := findRange(this)
			if r == nil {
				return elementGone
			}
			if id := w32.Load[w32.GUID](riid); id != iidUnknown && id != iidTextRange {
				return eNoInterface
			}
			r.addRef()
			w32.Store(out, this)
			return sOK
		})
	})
	ar := w32.Callback(func(this, _, _, _ uintptr) uintptr {
		if r := findRange(this); r != nil {
			return uintptr(r.addRef())
		}
		return 0
	})
	rl := w32.Callback(func(this, _, _, _ uintptr) uintptr {
		if r := findRange(this); r != nil {
			return uintptr(r.release())
		}
		return 0
	})
	// m wraps a method: it is given the field, its text and the range in it.
	type call struct {
		r *textRange
		n a11y.Node
		t []rune
		s textSpan
	}
	run := func(this uintptr, f func(c call) uint32) uintptr {
		return guard(func() uint32 {
			r := findRange(this)
			if r == nil {
				return elementGone
			}
			n, t, s, ok := r.read()
			if !ok {
				return elementGone
			}
			return f(call{r, n, t, s})
		})
	}
	m := func(f func(x call, a, b, c uintptr) uint32) uintptr {
		return w32.Callback(func(this, a, b, c uintptr) uintptr {
			return run(this, func(x call) uint32 { return f(x, a, b, c) })
		})
	}
	m5 := func(f func(x call, a, b, c, d uintptr) uint32) uintptr {
		return w32.Callback5(func(this, a, b, c, d uintptr) uintptr {
			return run(this, func(x call) uint32 { return f(x, a, b, c, d) })
		})
	}
	// other is the argument range, which has to be one of this field's.
	other := func(x call, p uintptr) (textSpan, bool) {
		o := findRange(p)
		if o == nil || o.b != x.r.b || o.id != x.r.id {
			return textSpan{}, false
		}
		reg.Lock()
		defer reg.Unlock()
		return o.span.within(x.t), true
	}
	known := func(unit int32) bool { return unit >= unitCharacter && unit <= unitDocument }
	empty := func(out uintptr) uint32 {
		if out == 0 {
			return ePointer
		}
		psa := w32.NewSafeArrayUnknown(nil)
		if psa == 0 {
			return eFail
		}
		w32.Store(out, psa)
		return sOK
	}
	// sel asks the application to select a span.
	sel := func(x call, s textSpan) uint32 {
		if x.n.States.Has(a11y.StateDisabled) {
			return elementNotEnabled
		}
		if !x.n.HasAction(a11y.ActionSetSelection) {
			return invalidOperation
		}
		if !x.r.b.p.Perform(x.r.id, a11y.ActionSetSelection, a11y.ActionArgs{Start: s.start, End: s.end}) {
			return eFail
		}
		return sOK
	}

	rangeSet = w32.NewVtable(qi, ar, rl,
		m(func(x call, out, _, _ uintptr) uint32 { // Clone
			return putNewRange(out, x.r.b, x.r.id, x.s)
		}),
		m(func(x call, p, out, _ uintptr) uint32 { // Compare
			o, ok := other(x, p)
			return putI32(out, b2i(ok && o == x.s))
		}),
		m5(func(x call, end, p, targetEnd, out uintptr) uint32 { // CompareEndpoints
			o, ok := other(x, p)
			if !ok {
				return eInvalidArg
			}
			return putI32(out, int32(x.s.offset(int(int32(end)))-o.offset(int(int32(targetEnd)))))
		}),
		m(func(x call, unit, _, _ uintptr) uint32 { // ExpandToEnclosingUnit
			if !known(int32(unit)) {
				return eInvalidArg
			}
			x.r.set(expand(x.t, x.s, int(int32(unit)), a11ytree.LineStarts(&x.n)...))
			return sOK
		}),
		m5(func(x call, attr, val, _, out uintptr) uint32 { // FindAttribute
			if out == 0 || val == 0 {
				return ePointer
			}
			w32.Store(out, uintptr(0))
			v := w32.Load[w32.Variant](val)
			if int32(attr) != attrIsReadOnly || v.VT != w32.VT_BOOL || (uint16(v.Data[0]) != 0) != readOnly(&x.n) {
				return sOK
			}
			return putNewRange(out, x.r.b, x.r.id, x.s)
		}),
		m5(func(x call, str, backward, ignoreCase, out uintptr) uint32 { // FindText
			if out == 0 {
				return ePointer
			}
			w32.Store(out, uintptr(0))
			// The string comes from another process: bound its length.
			needle, ok := w32.ReadWString(str, 1<<16)
			if !ok || needle == "" {
				return eInvalidArg
			}
			found, ok := findText(x.t, x.s, needle, int32(backward) != 0, int32(ignoreCase) != 0)
			if !ok {
				return sOK
			}
			return putNewRange(out, x.r.b, x.r.id, found)
		}),
		m(func(x call, attr, out, _ uintptr) uint32 { // GetAttributeValue
			if out == 0 {
				return ePointer
			}
			if int32(attr) == attrIsReadOnly {
				w32.Store(out, w32.VariantBool(readOnly(&x.n)))
			} else {
				w32.Store(out, w32.VariantNotSupported())
			}
			return sOK
		}),
		m(func(x call, out, _, _ uintptr) uint32 { // GetBoundingRectangles: one a line
			if out == 0 {
				return ePointer
			}
			var v []float64
			if g, ok := x.r.b.geometry(); ok && x.s.start < x.s.end {
				rects := a11ytree.RangeRects(&x.n, x.s.start, x.s.end)
				if len(rects) == 0 {
					rects = []a11y.Rect{x.n.Bounds}
				}
				for _, r := range rects {
					at := x.n
					at.Bounds = r
					if rc := g.rectOf(&at, false); !g.offscreen(rc) && !math.IsNaN(rc.w) {
						v = append(v, rc.l, rc.t, rc.w, rc.h)
					}
				}
			}
			psa := w32.NewSafeArrayR8(v)
			if psa == 0 {
				return eFail
			}
			w32.Store(out, psa)
			return sOK
		}),
		m(func(x call, out, _, _ uintptr) uint32 { // GetEnclosingElement
			if out == 0 {
				return ePointer
			}
			w32.Store(out, uintptr(0))
			if e := x.r.b.acquire(x.r.id); e != nil {
				w32.Store(out, e.slot(kSimple))
			}
			return sOK
		}),
		m(func(x call, max, out, _ uintptr) uint32 { // GetText
			if out == 0 {
				return ePointer
			}
			if int32(max) < -1 {
				return eInvalidArg
			}
			w32.Store(out, w32.NewBSTR(clipUTF16(x.t[x.s.start:x.s.end], int(int32(max)))))
			return sOK
		}),
		m(func(x call, unit, count, out uintptr) uint32 { // Move
			if !known(int32(unit)) {
				return eInvalidArg
			}
			s, moved := moveRange(x.t, x.s, int(int32(unit)), int(int32(count)), a11ytree.LineStarts(&x.n)...)
			x.r.set(s)
			return putI32(out, int32(moved))
		}),
		m5(func(x call, end, unit, count, out uintptr) uint32 { // MoveEndpointByUnit
			if !known(int32(unit)) {
				return eInvalidArg
			}
			s, moved := moveEndpoint(x.t, x.s, int(int32(end)), int(int32(unit)), int(int32(count)), a11ytree.LineStarts(&x.n)...)
			x.r.set(s)
			return putI32(out, int32(moved))
		}),
		m(func(x call, end, p, targetEnd uintptr) uint32 { // MoveEndpointByRange
			o, ok := other(x, p)
			if !ok {
				return eInvalidArg
			}
			x.r.set(setEndpoint(x.s, int(int32(end)), o.offset(int(int32(targetEnd)))))
			return sOK
		}),
		m(func(x call, _, _, _ uintptr) uint32 { return sel(x, x.s) }), // Select
		// One selection at a time: nothing is added to it or taken from it.
		m(func(call, uintptr, uintptr, uintptr) uint32 { return invalidOperation }), // AddToSelection
		m(func(call, uintptr, uintptr, uintptr) uint32 { return invalidOperation }), // RemoveFromSelection
		m(func(call, uintptr, uintptr, uintptr) uint32 { return sOK }),              // ScrollIntoView
		m(func(_ call, out, _, _ uintptr) uint32 { return empty(out) }))             // GetChildren
}
