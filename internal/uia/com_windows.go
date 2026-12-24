//go:build windows

package uia

import (
	"math"
	"os"
	"sync"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/a11y"
	"recursiveai.org/go/oneplatform/internal/a11ytree"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// HRESULTs the providers return
// (https://learn.microsoft.com/windows/win32/winauto/uiauto-error-codes).
const (
	sOK               = 0
	eFail             = 0x80004005
	eNoInterface      = 0x80004002
	ePointer          = 0x80004003
	eInvalidArg       = 0x80070057
	elementNotEnabled = 0x80040200
	elementGone       = 0x80040201 // UIA_E_ELEMENTNOTAVAILABLE
	notSupported      = 0x80040204
)

func hr(v uint32) uintptr { return uintptr(v) }

// The interfaces an element exposes. Each has its own slot in the element's
// block: COM identifies an interface by the address of a pointer to its
// method table.
const (
	kSimple = iota
	kFragment
	kFragmentRoot
	kInvoke
	kToggle
	kValue
	kRange
	kSelItem
	kExpand
	kAdvise
	kGrid
	kGridItem
	kTable
	kTableItem
	kText
	kScroll
	kSelection
	kWindow
	nKinds
)

// A slot is four words: the method table, the element's key, the interface
// kind and a spare. The system holds slot addresses; the Go side finds the
// element from the key.
const slotSize = 32

// IIDs of the interfaces (uiautomationcore.h).
var iids = [nKinds]w32.GUID{
	kSimple:       {Data1: 0xD6DD68D1, Data2: 0x86FD, Data3: 0x4332, Data4: [8]byte{0x86, 0x66, 0x9A, 0xBE, 0xDE, 0xA2, 0xD2, 0x4C}},
	kFragment:     {Data1: 0xF7063DA8, Data2: 0x8359, Data3: 0x439C, Data4: [8]byte{0x92, 0x97, 0xBB, 0xC5, 0x29, 0x9A, 0x7D, 0x87}},
	kFragmentRoot: {Data1: 0x620CE2A5, Data2: 0xAB8F, Data3: 0x40A9, Data4: [8]byte{0x86, 0xCB, 0xDE, 0x3C, 0x75, 0x59, 0x9B, 0x58}},
	kInvoke:       {Data1: 0x54FCB24B, Data2: 0xE18E, Data3: 0x47A2, Data4: [8]byte{0xB4, 0xD3, 0xEC, 0xCB, 0xE7, 0x75, 0x99, 0xA2}},
	kToggle:       {Data1: 0x56D00BD0, Data2: 0xC4F4, Data3: 0x433C, Data4: [8]byte{0xA8, 0x36, 0x1A, 0x52, 0xA5, 0x7E, 0x08, 0x92}},
	kValue:        {Data1: 0xC7935180, Data2: 0x6FB3, Data3: 0x4201, Data4: [8]byte{0xB1, 0x74, 0x7D, 0xF7, 0x3A, 0xDB, 0xF6, 0x4A}},
	kRange:        {Data1: 0x36DC7AEF, Data2: 0x33E6, Data3: 0x4691, Data4: [8]byte{0xAF, 0xE1, 0x2B, 0xE7, 0x27, 0x4B, 0x3D, 0x33}},
	kSelItem:      {Data1: 0x2ACAD808, Data2: 0xB2D4, Data3: 0x452D, Data4: [8]byte{0xA4, 0x07, 0x91, 0xFF, 0x1A, 0xD1, 0x67, 0xB2}},
	kExpand:       {Data1: 0xD847D3A5, Data2: 0xCAB0, Data3: 0x4A98, Data4: [8]byte{0x8C, 0x32, 0xEC, 0xB4, 0x5C, 0x59, 0xAD, 0x24}},
	kAdvise:       {Data1: 0xA407B27B, Data2: 0x0F6D, Data3: 0x4427, Data4: [8]byte{0x92, 0x92, 0x47, 0x3C, 0x7B, 0xF9, 0x32, 0x58}},
	kGrid:         {Data1: 0xB17D6187, Data2: 0x0907, Data3: 0x464B, Data4: [8]byte{0xA1, 0x68, 0x0E, 0xF1, 0x7A, 0x15, 0x72, 0xB1}},
	kGridItem:     {Data1: 0xD02541F1, Data2: 0xFB81, Data3: 0x4D64, Data4: [8]byte{0xAE, 0x32, 0xF5, 0x20, 0xF8, 0xA6, 0xDB, 0xD1}},
	kTable:        {Data1: 0x9C860395, Data2: 0x97B3, Data3: 0x490A, Data4: [8]byte{0xB5, 0x2A, 0x85, 0x8C, 0xC2, 0x2A, 0xF1, 0x66}},
	kTableItem:    {Data1: 0xB9734FA6, Data2: 0x771F, Data3: 0x4D78, Data4: [8]byte{0x9C, 0x90, 0x25, 0x17, 0x99, 0x93, 0x49, 0xCD}},
	kText:         {Data1: 0x3589C92C, Data2: 0x63F3, Data3: 0x4367, Data4: [8]byte{0x99, 0xBB, 0xAD, 0xA6, 0x53, 0xB7, 0x7C, 0xF2}},
	kScroll:       {Data1: 0x2360C714, Data2: 0x4BF1, Data3: 0x4B26, Data4: [8]byte{0xBA, 0x65, 0x9B, 0x21, 0x31, 0x61, 0x27, 0xEB}},
	kWindow:       {Data1: 0x987DF77B, Data2: 0xDB06, Data3: 0x4D77, Data4: [8]byte{0x8F, 0x8A, 0x86, 0xA9, 0xC3, 0xBB, 0x90, 0xB9}},
	kSelection:    {Data1: 0xFB8B03AF, Data2: 0x3BDF, Data3: 0x48D4, Data4: [8]byte{0xBD, 0x36, 0x1A, 0x65, 0x79, 0x3B, 0xE1, 0x68}},
}

var iidUnknown = w32.GUID{Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

// elem is the COM object for one node. Its block holds nKinds slots, each
// pointing at the shared method table of its interface.
type elem struct {
	b    *Bridge
	id   a11y.NodeID
	key  uintptr
	mem  uintptr
	refs int32 // guarded by reg
	snap *stateSnap
}

func (e *elem) slot(k int) uintptr { return e.mem + uintptr(k)*slotSize }

// reg owns every live element, so none is collected while the system holds a
// reference, and finds the element behind a slot.
var reg struct {
	sync.Mutex
	objs map[uintptr]*elem
	next uintptr
}

func (b *Bridge) acquire(id a11y.NodeID) *elem {
	vt := tables()
	n, hasNode := b.p.Node(id)
	rid := b.p.Root()
	reg.Lock()
	defer reg.Unlock()
	if b.closed {
		return nil
	}
	// The window's root object is created once and stays the root whatever
	// node the provider currently calls its root: UI Automation holds it as
	// the fragment root and the window's host element.
	if b.root != nil && id == rid {
		b.elems[id] = b.root
		b.root.refs++
		return b.root
	}
	e := b.elems[id]
	if e != nil && e == b.root {
		e = nil // the root's old id is an ordinary node in the new tree
	}
	if e == nil {
		mem := w32.AllocOS(nKinds * slotSize)
		if mem == 0 {
			return nil
		}
		if reg.objs == nil {
			reg.objs = map[uintptr]*elem{}
		}
		reg.next++
		e = &elem{b: b, id: id, key: reg.next, mem: mem}
		if hasNode {
			s := snapOf(&n)
			e.snap = &s
		}
		for k := 0; k < nKinds; k++ {
			w32.Store(e.slot(k), vt[k])
			w32.Store(e.slot(k)+8, e.key)
			w32.Store(e.slot(k)+16, uintptr(k))
		}
		reg.objs[e.key] = e
		b.elems[id] = e
	}
	e.refs++
	return e
}

func (e *elem) addRef() int32 {
	reg.Lock()
	defer reg.Unlock()
	e.refs++
	return e.refs
}

func (e *elem) release() int32 {
	reg.Lock()
	defer reg.Unlock()
	e.refs--
	if e.refs > 0 {
		return e.refs
	}
	delete(reg.objs, e.key)
	if e.b.elems[e.id] == e {
		delete(e.b.elems, e.id)
	}
	w32.FreeOS(e.mem)
	e.mem = 0
	return 0
}

// find returns the element behind an interface pointer the system passed in.
func find(this uintptr) (*elem, int) {
	if this == 0 {
		return nil, 0
	}
	key := w32.Load[uintptr](this + 8)
	kind := int(w32.Load[uintptr](this + 16))
	reg.Lock()
	e := reg.objs[key]
	reg.Unlock()
	if e == nil || kind < 0 || kind >= nKinds {
		return nil, 0
	}
	return e, kind
}

// node reads the element's node from the provider.
func (e *elem) node() (a11y.Node, bool) {
	if e.b.isClosed() {
		return a11y.Node{}, false
	}
	return e.b.p.Node(e.nodeID())
}

func (b *Bridge) isClosed() bool {
	reg.Lock()
	defer reg.Unlock()
	return b.closed
}

// Bridge serves a provider's tree to UI Automation for one window.
type Bridge struct {
	host Host
	p    a11y.Provider

	elems  map[a11y.NodeID]*elem // guarded by reg
	closed bool                  // guarded by reg
	index  map[a11y.NodeID]int32 // 32-bit runtime indexes of ids that do not fit; guarded by reg
	root   *elem
	// layouts holds the tables a client has asked about, until the
	// application reports a change; guarded by reg.
	layouts map[a11y.NodeID]*a11ytree.Layout

	active      atomic.Bool
	activations atomic.Int32
	qmu         sync.Mutex
	queue       []a11y.Notification // guarded by qmu
	wake        w32.Signal
	done        chan struct{}
	stopped     chan struct{}
	closeOnce   sync.Once
}

var (
	tablesOnce sync.Once
	tableSet   [nKinds]uintptr
)

// guard runs a method body so no panic reaches the system's thread.
func guard(f func() uint32) (r uintptr) {
	defer func() {
		if recover() != nil {
			r = hr(eFail)
		}
	}()
	return hr(f())
}

func setOut(out, v uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, v)
	return sOK
}

// tables builds the method tables once. A table is the three IUnknown
// methods then the interface's own, in the order the interface declares them.
func tables() *[nKinds]uintptr {
	tablesOnce.Do(func() {
		qi := w32.Callback(func(this, riid, out, _ uintptr) uintptr {
			return guard(func() uint32 { return queryInterface(this, riid, out) })
		})
		ar := w32.Callback(func(this, _, _, _ uintptr) uintptr {
			if e, _ := find(this); e != nil {
				return uintptr(e.addRef())
			}
			return 0
		})
		rl := w32.Callback(func(this, _, _, _ uintptr) uintptr {
			if e, _ := find(this); e != nil {
				return uintptr(e.release())
			}
			return 0
		})
		m := func(f func(e *elem, a, b, c uintptr) uint32) uintptr {
			return w32.Callback(func(this, a, b, c uintptr) uintptr {
				return guard(func() uint32 {
					e, _ := find(this)
					if e == nil {
						return elementGone
					}
					return f(e, a, b, c)
				})
			})
		}
		tableSet[kSimple] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, a, _, _ uintptr) uint32 { return putI32(a, providerOptions) }),
			m((*elem).getPattern), m((*elem).getProperty), m((*elem).hostProvider))
		tableSet[kFragment] = w32.NewVtable(qi, ar, rl,
			m((*elem).navigate), m((*elem).runtimeID), m((*elem).boundingRect),
			m(func(e *elem, a, _, _ uintptr) uint32 { return setOut(a, 0) }), // GetEmbeddedFragmentRoots
			m((*elem).setFocus), m((*elem).fragmentRoot))
		fromPoint := m((*elem).fromPoint)
		fromPointThunk := w32.DoubleThunk(fromPoint, 2)
		tableSet[kFragmentRoot] = w32.NewVtable(qi, ar, rl, fromPointThunk, m((*elem).getFocus))
		tableSet[kInvoke] = w32.NewVtable(qi, ar, rl, m(func(e *elem, _, _, _ uintptr) uint32 { return e.invoke() }))
		tableSet[kToggle] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.toggle() }),
			m((*elem).toggleState))
		tableSet[kValue] = w32.NewVtable(qi, ar, rl, m((*elem).setValue), m((*elem).getValue), m((*elem).valueReadOnly))
		setRange := w32.DoubleThunk(m((*elem).setRange), 1)
		tableSet[kRange] = w32.NewVtable(qi, ar, rl, setRange,
			m((*elem).rangeValue), m((*elem).rangeReadOnly),
			m(func(e *elem, a, _, _ uintptr) uint32 { return e.rangeProp(a, 'M') }),
			m(func(e *elem, a, _, _ uintptr) uint32 { return e.rangeProp(a, 'm') }),
			m(func(e *elem, a, _, _ uintptr) uint32 { return e.rangeProp(a, 'L') }),
			m(func(e *elem, a, _, _ uintptr) uint32 { return e.rangeProp(a, 'S') }))
		tableSet[kSelItem] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.selectItem(false) }),
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.selectItem(true) }),
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.deselect() }),
			m((*elem).isSelected),
			m((*elem).selectionContainer))
		// IRawElementProviderAdviseEvents: the core tells the root which events a
		// client wants (AdviseEventAdded, AdviseEventRemoved).
		tableSet[kAdvise] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, a, b, _ uintptr) uint32 { return sOK }),
			m(func(e *elem, a, b, _ uintptr) uint32 { return sOK }))
		tableSet[kExpand] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.act(a11y.ActionExpand) }),
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.act(a11y.ActionCollapse) }),
			m((*elem).expandState))
		tableSet[kScroll] = w32.NewVtable(qi, ar, rl,
			m(func(e *elem, _, _, _ uintptr) uint32 { return e.act(a11y.ActionScrollIntoView) }))
		tableSet[kSelection] = w32.NewVtable(qi, ar, rl,
			m((*elem).getSelection), m((*elem).canSelectMultiple),
			m(func(e *elem, a, _, _ uintptr) uint32 { return putI32(a, 0) })) // IsSelectionRequired
		// IWindowProvider, for a dialog in the page: it says whether it is modal
		// and takes no orders (uiautomationcore.h gives the method order).
		refused := m(func(*elem, uintptr, uintptr, uintptr) uint32 { return invalidOperation })
		says := func(f func(n *a11y.Node) int32) uintptr {
			return m(func(e *elem, a, _, _ uintptr) uint32 {
				n, ok := e.node()
				if !ok {
					return elementGone
				}
				return putI32(a, f(&n))
			})
		}
		no := says(func(*a11y.Node) int32 { return 0 })
		tableSet[kWindow] = w32.NewVtable(qi, ar, rl,
			refused, refused, // SetVisualState, Close
			m(func(_ *elem, _, a, _ uintptr) uint32 { return putI32(a, 1) }), // WaitForInputIdle
			no, no, // CanMaximize, CanMinimize
			says(func(n *a11y.Node) int32 { return b2i(n.States.Has(a11y.StateModal)) }),
			no, // WindowVisualState_Normal
			says(func(*a11y.Node) int32 { return 2 }), // ReadyForUserInteraction
			no) // IsTopmost
		patternTables(qi, ar, rl, m)
	})
	return &tableSet
}

func putI32(out uintptr, v int32) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, v)
	return sOK
}

func putF64(out uintptr, v float64) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, v)
	return sOK
}

// queryInterface is IUnknown::QueryInterface
// (https://learn.microsoft.com/windows/win32/api/unknwn/nf-unknwn-iunknown-queryinterface(refiid_void)).
func queryInterface(this, riid, out uintptr) uint32 {
	if out == 0 || riid == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	e, _ := find(this)
	if e == nil {
		return elementGone
	}
	id := w32.Load[w32.GUID](riid)
	kind := -1
	if id == iidUnknown {
		kind = kSimple
	} else {
		for k, g := range iids {
			if g == id {
				kind = k
				break
			}
		}
	}
	if kind < 0 || !e.offers(kind) {
		return eNoInterface
	}
	e.addRef()
	w32.Store(out, e.slot(kind))
	return sOK
}

// offers reports whether the element has the interface: patterns by what the
// node supports, the fragment root only for the window's root.
func (e *elem) offers(kind int) bool {
	switch kind {
	case kSimple, kFragment:
		return true
	case kFragmentRoot:
		return e.isRoot()
	case kAdvise:
		return e.isRoot()
	}
	n, ok := e.node()
	if !ok {
		return false
	}
	if !patternsOf(&n).has(patternBit[kind]) {
		return false
	}
	if kind == kGridItem || kind == kTableItem {
		_, ok = a11ytree.TableOf(e.b.p, e.nodeID())
	}
	return ok
}

var patternBit = [nKinds]patterns{kInvoke: patInvokeBit, kToggle: patToggleBit, kValue: patValueBit,
	kRange: patRangeBit, kSelItem: patSelItemBit, kExpand: patExpandBit,
	kGrid: patTableBit, kGridItem: patCellBit, kTable: patTableBit, kTableItem: patCellBit, kText: patTextBit,
	kScroll: patScrollBit, kSelection: patSelectionBit, kWindow: patWindowBit}

// isRoot reports whether this is the window's root object, the one created
// for the window, as opposed to whichever node the provider calls its root.
func (e *elem) isRoot() bool { return e == e.b.root }

// nodeID is the node the element stands for now: the provider's current root
// for the root object, so a swapped tree changes what it reports and never
// its identity.
func (e *elem) nodeID() a11y.NodeID {
	if e.isRoot() {
		return e.b.p.Root()
	}
	return e.id
}

// getPattern is IRawElementProviderSimple::GetPatternProvider
// (https://learn.microsoft.com/windows/win32/api/uiautomationcore/nf-uiautomationcore-irawelementprovidersimple-getpatternprovider).
func (e *elem) getPattern(pattern, out, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	kind := -1
	switch int32(pattern) {
	case patInvoke:
		kind = kInvoke
	case patToggle:
		kind = kToggle
	case patValue:
		kind = kValue
	case patRangeValue:
		kind = kRange
	case patSelItem:
		kind = kSelItem
	case patExpand:
		kind = kExpand
	case patGrid:
		kind = kGrid
	case patGridItem:
		kind = kGridItem
	case patTable:
		kind = kTable
	case patTableItem:
		kind = kTableItem
	case patText:
		kind = kText
	case patScrollItem:
		kind = kScroll
	case patSelection:
		kind = kSelection
	case patWindow:
		kind = kWindow
	}
	if kind < 0 || !e.offers(kind) {
		return sOK
	}
	e.addRef()
	w32.Store(out, e.slot(kind))
	return sOK
}

// getProperty is IRawElementProviderSimple::GetPropertyValue; a VT_EMPTY
// answer means the default.
func (e *elem) getProperty(prop, out, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, w32.Variant{})
	if int32(prop) == propProcessID {
		// The owning process: UI Automation attributes an event to a process by
		// this, and a client scoped to the process drops an element without one.
		w32.Store(out, w32.VariantI4(int32(os.Getpid())))
		return sOK
	}
	n, ok := e.node()
	if !ok {
		return sOK
	}
	ctx := e.ctx(&n)
	v := property(&n, ctx, int32(prop))
	var vv w32.Variant
	switch v.kind {
	case vI4:
		vv = w32.VariantI4(v.i)
	case vBool:
		vv = w32.VariantBool(v.i != 0)
	case vR8:
		vv = w32.VariantR8(v.f)
	case vStr:
		vv = w32.VariantBSTR(v.s)
	case vCulture:
		id := w32.LocaleNameToLCID(v.s)
		if id == 0 {
			return sOK
		}
		vv = w32.VariantI4(int32(id))
	case vElement:
		t := e.b.existing((*v.ids)[0])
		if t == nil {
			return sOK
		}
		vv = w32.VariantUnknown(t.slot(kSimple))
	case vElements:
		psa := e.b.safeArray(*v.ids)
		if psa == 0 {
			return sOK
		}
		vv = w32.VariantUnknowns(psa)
	default:
		return sOK
	}
	w32.Store(out, vv)
	return sOK
}

func (e *elem) ctx(n *a11y.Node) nodeCtx {
	c := nodeCtx{root: e.isRoot(), focused: e.b.p.Focused()}
	if e.b.host.Title != nil {
		c.title = e.b.host.Title()
	}
	g, ok := e.b.geometry()
	r := g.rectOf(n, c.root)
	c.offscreen = !ok || g.offscreen(r)
	return c
}

// hostProvider is get_HostRawElementProvider: the window's own provider, so
// UI Automation merges the window and the provider's tree.
func (e *elem) hostProvider(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	if !e.isRoot() {
		return sOK
	}
	w32.UiaHostProviderFromHwnd(e.b.host.HWND, out)
	return sOK
}

// UI Automation navigation directions
// (https://learn.microsoft.com/windows/win32/api/uiautomationcore/ne-uiautomationcore-navigatedirection).
const (
	navParent = iota
	navNext
	navPrev
	navFirst
	navLast
)

// exists returns the node if the provider still has it.
func (e *elem) exists(id a11y.NodeID) bool {
	_, ok := e.b.p.Node(id)
	return ok && id != 0
}

func (e *elem) navigate(dir, out, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	var target a11y.NodeID
	switch int(dir) {
	case navParent:
		if !e.isRoot() {
			target = n.Parent
			if target == 0 {
				target = e.b.p.Root()
			}
		}
	case navFirst:
		for _, c := range n.Children {
			if e.exists(c) {
				target = c
				break
			}
		}
	case navLast:
		for i := len(n.Children) - 1; i >= 0; i-- {
			if e.exists(n.Children[i]) {
				target = n.Children[i]
				break
			}
		}
	case navNext, navPrev:
		if e.isRoot() {
			break
		}
		pid := n.Parent
		if pid == 0 {
			pid = e.b.p.Root()
		}
		par, ok := e.b.p.Node(pid)
		if !ok {
			break
		}
		at := -1
		for i, c := range par.Children {
			if c == e.id {
				at = i
				break
			}
		}
		if at < 0 {
			break
		}
		if int(dir) == navNext {
			for i := at + 1; i < len(par.Children); i++ {
				if e.exists(par.Children[i]) {
					target = par.Children[i]
					break
				}
			}
		} else {
			for i := at - 1; i >= 0; i-- {
				if e.exists(par.Children[i]) {
					target = par.Children[i]
					break
				}
			}
		}
	}
	if target == 0 {
		return sOK
	}
	t := e.b.acquire(target)
	if t == nil {
		return sOK
	}
	w32.Store(out, t.slot(kFragment))
	return sOK
}

// runtimeID is GetRuntimeId. The window's root returns none (the hosting
// window supplies it); the others start with UiaAppendRuntimeId, which the
// system replaces with the window's identifier, then the node's ID in two
// 32-bit halves.
func (e *elem) runtimeID(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	if e.isRoot() {
		return sOK
	}
	const uiaAppendRuntimeID = 3
	psa := w32.NewSafeArrayI4([]int32{uiaAppendRuntimeID, e.b.runtimeIndex(e.id)})
	w32.Store(out, psa)
	return sOK
}

// geom is the window's client area on the desktop in physical pixels and the
// scale from logical pixels.
type geom struct {
	x, y, w, h float64
	scale      float64
}

type rect struct{ l, t, w, h float64 }

func (b *Bridge) geometry() (geom, bool) {
	g, ok := w32.ClientGeometry(b.host.HWND)
	if !ok {
		return geom{scale: 1}, false
	}
	s := 1.0
	if g.DPI > 0 {
		s = float64(g.DPI) / 96
	}
	return geom{x: float64(g.X), y: float64(g.Y), w: float64(g.W), h: float64(g.H), scale: s}, true
}

// rectOf is a node's rectangle on the desktop: the window's client area for
// the root, else the node's window-relative bounds scaled and offset.
func (g geom) rectOf(n *a11y.Node, root bool) rect {
	if root {
		return rect{g.x, g.y, g.w, g.h}
	}
	bd := n.Bounds
	if bd.Width <= 0 || bd.Height <= 0 {
		return rect{}
	}
	return rect{g.x + bd.X*g.scale, g.y + bd.Y*g.scale, bd.Width * g.scale, bd.Height * g.scale}
}

// offscreen is true for an empty rectangle or one outside the client area.
func (g geom) offscreen(r rect) bool {
	if r.w <= 0 || r.h <= 0 {
		return true
	}
	return r.l >= g.x+g.w || r.t >= g.y+g.h || r.l+r.w <= g.x || r.t+r.h <= g.y
}

func (e *elem) boundingRect(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	g, _ := e.b.geometry()
	r := g.rectOf(&n, e.isRoot())
	w32.Store(out, [4]float64{r.l, r.t, r.w, r.h})
	return sOK
}

func (e *elem) setFocus(_, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if n.States.Has(a11y.StateDisabled) {
		return elementNotEnabled
	}
	if e.isRoot() {
		return sOK
	}
	// A node that can take focus is given it, whatever actions it lists: a
	// button lists press alone.
	if n.States.Has(a11y.StateFocusable) && !n.HasAction(a11y.ActionFocus) {
		if !e.b.p.Perform(e.nodeID(), a11y.ActionFocus, a11y.ActionArgs{}) {
			return eFail
		}
		return sOK
	}
	return e.act(a11y.ActionFocus)
}

func (e *elem) fragmentRoot(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	r := e.b.acquire(e.b.p.Root())
	if r == nil {
		return sOK
	}
	w32.Store(out, r.slot(kFragmentRoot))
	return sOK
}

// fromPoint is ElementProviderFromPoint; x and y arrive as integer words
// through the double stub.
func (e *elem) fromPoint(xBits, yBits, out uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	x, y := math.Float64frombits(uint64(xBits)), math.Float64frombits(uint64(yBits))
	if math.IsNaN(x) || math.IsNaN(y) {
		return eInvalidArg
	}
	g, ok := e.b.geometry()
	if !ok {
		return sOK
	}
	hit := e.b.p.HitTest((x-g.x)/g.scale, (y-g.y)/g.scale)
	if hit == 0 {
		return sOK
	}
	t := e.b.acquire(hit)
	if t == nil {
		return sOK
	}
	w32.Store(out, t.slot(kFragment))
	return sOK
}

func (e *elem) getFocus(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	f := e.b.p.Focused()
	if f == 0 {
		return sOK
	}
	t := e.b.acquire(f)
	if t == nil {
		return sOK
	}
	w32.Store(out, t.slot(kFragment))
	return sOK
}

// act performs an action the node declares; a disabled node refuses it.
func (e *elem) actArgs(a a11y.Action, args a11y.ActionArgs) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if n.States.Has(a11y.StateDisabled) {
		return elementNotEnabled
	}
	if !n.HasAction(a) {
		return notSupported
	}
	if !e.b.p.Perform(e.nodeID(), a, args) {
		return eFail
	}
	return sOK
}

func (e *elem) act(a a11y.Action) uint32 { return e.actArgs(a, a11y.ActionArgs{}) }

// press does what Invoke, Toggle and Select mean to a node: it presses it.
// Clients that want focus first call SetFocus themselves.
func (e *elem) press() uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if n.States.Has(a11y.StateDisabled) {
		return elementNotEnabled
	}
	if !n.HasAction(a11y.ActionPress) {
		return notSupported
	}
	return e.act(a11y.ActionPress)
}

func (e *elem) invoke() uint32 { return e.press() }
func (e *elem) toggle() uint32 { return e.press() }

func (e *elem) toggleState(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	return putI32(out, toggleState(&n))
}

func (e *elem) setValue(str, _, _ uintptr) uint32 {
	// The string comes from another process: bound its length.
	const maxValueUnits = 1 << 16
	s, ok := w32.ReadWString(str, maxValueUnits)
	if !ok {
		return eInvalidArg
	}
	n, found := e.node()
	if !found {
		return elementGone
	}
	if n.States.Has(a11y.StateReadOnly) {
		return elementNotEnabled
	}
	return e.actArgs(a11y.ActionSetValue, a11y.ActionArgs{Text: s})
}

func (e *elem) getValue(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	w32.Store(out, w32.NewBSTR(valueText(&n)))
	return sOK
}

func (e *elem) valueReadOnly(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	return putI32(out, b2i(readOnly(&n)))
}

// setRange is IRangeValueProvider::SetValue; the double arrives as its bits.
func (e *elem) setRange(bits, _, _ uintptr) uint32 {
	v := math.Float64frombits(uint64(bits))
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < span(&n).Min || v > span(&n).Max {
		return eInvalidArg
	}
	return e.actArgs(a11y.ActionSetValue, a11y.ActionArgs{Number: v, HasNumber: true})
}

func (e *elem) rangeValue(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok || !n.HasRange() {
		return elementGone
	}
	return putF64(out, span(&n).Value)
}

func (e *elem) rangeReadOnly(out, _, _ uintptr) uint32 { return e.valueReadOnly(out, 0, 0) }

func (e *elem) rangeProp(out uintptr, which byte) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	small, large := rangeSteps(&n)
	switch which {
	case 'M':
		return putF64(out, span(&n).Max)
	case 'm':
		return putF64(out, span(&n).Min)
	case 'L':
		return putF64(out, large)
	}
	return putF64(out, small)
}

// selectItem selects the node: the Press action where it has one, else
// SetSelection. add is AddToSelection, which does nothing when the node is
// already selected.
func (e *elem) selectItem(add bool) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if add && picked(&n) {
		return sOK
	}
	if n.HasAction(a11y.ActionPress) {
		return e.press()
	}
	return e.act(a11y.ActionSetSelection)
}

// deselect is RemoveFromSelection: it presses a selected node, which
// toggles it in a multi-selection list. A checked radio button cannot be
// unselected (UI Automation SelectionItem control pattern).
func (e *elem) deselect() uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	if !picked(&n) {
		return sOK
	}
	if n.HasAction(a11y.ActionPress) && n.Role != a11y.RoleRadioButton && n.Role != a11y.RoleMenuItemRadio {
		return e.press()
	}
	return notSupported
}

func (e *elem) isSelected(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	return putI32(out, b2i(picked(&n)))
}

func (e *elem) expandState(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	return putI32(out, expandState(&n))
}

// runtimeIndex is the 32-bit number a node has in its runtime identifier: the
// node's ID when that is a positive 32-bit value, else a stable index handed
// out once per ID and never reused while the bridge lives, so two nodes never
// share an identifier.
func (b *Bridge) runtimeIndex(id a11y.NodeID) int32 {
	if id > 0 && id < 1<<30 {
		return int32(id)
	}
	reg.Lock()
	defer reg.Unlock()
	if v, ok := b.index[id]; ok {
		return v
	}
	if b.index == nil {
		b.index = map[a11y.NodeID]int32{}
	}
	v := int32(1<<30) + int32(len(b.index))
	b.index[id] = v
	return v
}

// existing returns the element of a node with a reference for the caller, nil
// when the tree has no such node.
func (b *Bridge) existing(id a11y.NodeID) *elem {
	if _, ok := b.p.Node(id); !ok {
		return nil
	}
	return b.acquire(id)
}

// safeArray is a SAFEARRAY of the elements of the nodes, 0 when there is none.
func (b *Bridge) safeArray(ids []a11y.NodeID) uintptr {
	var held []*elem
	var ptrs []uintptr
	for _, id := range ids {
		if t := b.existing(id); t != nil {
			held = append(held, t)
			ptrs = append(ptrs, t.slot(kSimple))
		}
	}
	if len(ptrs) == 0 {
		return 0
	}
	psa := w32.NewSafeArrayUnknown(ptrs)
	if psa == 0 {
		for _, t := range held {
			t.release()
		}
	}
	return psa
}

// getSelection is ISelectionProvider::GetSelection.
func (e *elem) getSelection(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	if _, ok := e.node(); !ok {
		return elementGone
	}
	return e.putElements(out, a11ytree.Selected(e.b.p, e.nodeID()))
}

// canSelectMultiple is ISelectionProvider::get_CanSelectMultiple.
func (e *elem) canSelectMultiple(out, _, _ uintptr) uint32 {
	n, ok := e.node()
	if !ok {
		return elementGone
	}
	return putI32(out, b2i(a11ytree.Multiselectable(&n)))
}

// selectionContainer is ISelectionItemProvider::get_SelectionContainer.
func (e *elem) selectionContainer(out, _, _ uintptr) uint32 {
	if out == 0 {
		return ePointer
	}
	w32.Store(out, uintptr(0))
	if id, ok := a11ytree.SelectionContainer(e.b.p, e.nodeID()); ok {
		if t := e.b.acquire(id); t != nil {
			w32.Store(out, t.slot(kSimple))
		}
	}
	return sOK
}
