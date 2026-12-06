//go:build windows

package uia

import (
	"errors"
	"runtime"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/a11y"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Host is the window a bridge serves.
type Host struct {
	// HWND is the window handle.
	HWND uintptr
	// Title returns the window's title, the name of a root node without one.
	// It is called from UI Automation's threads, so it must not wait on the
	// window's own thread.
	Title func() string
	// OnThread runs f on the window's own thread and waits for it, reporting
	// false when it could not. UI Automation events are raised there, from the
	// thread that answered WM_GETOBJECT; nil raises them on a thread of the
	// bridge's own.
	OnThread func(f func()) bool
	// SetHook installs fn as the handler of WM_GETOBJECT messages for the
	// window, called on the window's thread; nil removes it. fn returns the
	// message result and whether it handled the message.
	SetHook func(fn func(wparam, lparam uintptr) (uintptr, bool))
}

// uiaRootObjectID is the object ID of a WM_GETOBJECT that asks for the
// window's UI Automation provider
// (https://learn.microsoft.com/windows/win32/winauto/wm-getobject-message-sample).
const uiaRootObjectID = -25

// eventQueue bounds the notifications waiting to be raised.
const eventQueue = 1024

// ErrUnavailable is returned when UIAutomationCore is not present.
var ErrUnavailable = errors.New("uia: UI Automation is not available")

// Attach serves p's tree to UI Automation for the window. The tree is read
// only when a client asks for the window's provider (WM_GETOBJECT): until
// then nothing is called on p. Close the bridge before or after the window.
func Attach(h Host, p a11y.Provider) (*Bridge, error) {
	if h.HWND == 0 || p == nil {
		return nil, errors.New("uia: no window or provider")
	}
	if !w32.UiaAvailable() {
		return nil, ErrUnavailable
	}
	wake, ok := w32.NewSignal()
	if !ok {
		return nil, errors.New("uia: cannot create the event signal")
	}
	b := &Bridge{host: h, p: p, elems: map[a11y.NodeID]*elem{}, wake: wake,
		done: make(chan struct{}), stopped: make(chan struct{})}
	b.root = b.acquire(p.Root())
	if b.root == nil {
		return nil, errors.New("uia: out of memory")
	}
	if probeOn("sta") && h.OnThread != nil {
		// The window's thread answers WM_GETOBJECT and, with the diagnostics on,
		// raises events: enter it into a single-threaded apartment.
		h.OnThread(func() { probeLog("CoInitializeEx STA -> %#x", uint32(w32.CoInitialize(false))) })
	}
	if h.SetHook != nil {
		h.SetHook(b.handleGetObject)
	}
	go b.raiseLoop()
	return b, nil
}

// handleGetObject answers WM_GETOBJECT with the window's provider
// (https://learn.microsoft.com/windows/win32/api/uiautomationcoreapi/nf-uiautomationcoreapi-uiareturnrawelementprovider).
func (b *Bridge) handleGetObject(wparam, lparam uintptr) (uintptr, bool) {
	probeLog("WM_GETOBJECT wparam=%#x lparam=%#x", wparam, lparam)
	if int32(lparam) != uiaRootObjectID || b.isClosed() {
		return 0, false
	}
	e := b.acquire(b.p.Root())
	if e == nil {
		return 0, false
	}
	r := w32.UiaReturnRawElementProvider(b.host.HWND, wparam, lparam, e.slot(kSimple))
	e.release()
	b.active.Store(true)
	b.activations.Add(1)
	return r, true
}

// Active reports whether UI Automation has asked for the window's tree.
func (b *Bridge) Active() bool { return b.active.Load() }

// Activations counts the times UI Automation asked for the window's tree.
func (b *Bridge) Activations() int { return int(b.activations.Load()) }

// Err returns nil: a failure to raise an event is not one the application
// can act on.
func (b *Bridge) Err() error { return nil }

// Notify reports a change of the tree to UI Automation clients. The tree must
// already show the change. It is safe for concurrent use and does nothing
// when no client is listening.
func (b *Bridge) Notify(n a11y.Notification) {
	if b.isClosed() {
		return
	}
	b.qmu.Lock()
	if len(b.queue) < eventQueue {
		b.queue = append(b.queue, n)
	}
	b.qmu.Unlock()
	b.wake.Set()
}

// Close disconnects the window's provider. It is safe to call twice.
func (b *Bridge) Close() error {
	b.closeOnce.Do(func() {
		if b.host.SetHook != nil {
			b.host.SetHook(nil)
		}
		reg.Lock()
		b.closed = true
		reg.Unlock()
		close(b.done)
		b.wake.Set()
		<-b.stopped
		b.wake.Close()
		w32.UiaReturnRawElementProvider(b.host.HWND, 0, 0, 0)
		if b.root != nil {
			w32.UiaDisconnectProvider(b.root.slot(kSimple))
			b.root.release()
		}
	})
	return nil
}

// raiseLoop raises events on a thread of its own, in the multithreaded
// apartment, in the order the application notified them. The thread pumps its
// window messages while it waits: UI Automation's event machinery creates
// windows on the thread that raises events, and a window whose messages are
// never dispatched delivers nothing.
func (b *Bridge) raiseLoop() {
	runtime.LockOSThread()
	defer close(b.stopped)
	w32.CoInitialize(true)
	for {
		b.wake.WaitAndPump()
		select {
		case <-b.done:
			return
		default:
		}
		b.qmu.Lock()
		batch := b.queue
		b.queue = nil
		b.qmu.Unlock()
		for _, n := range batch {
			n := n
			if probeOn("direct") || b.host.OnThread == nil || !b.host.OnThread(func() { b.raise(n) }) {
				b.raise(n)
			}
		}
	}
}

// raise turns a notification into UI Automation events: focus into
// AutomationFocusChanged, name and value into property changes, state flags
// into the property each backs, selection into ElementSelected, structure
// into a ChildrenInvalidated change and an announcement into a notification
// event.
func (b *Bridge) raise(n a11y.Notification) {
	raising.Store(true)
	defer raising.Store(false)
	listening := w32.UiaClientsAreListening()
	probeLog("raise kind=%v listening=%v", n.Kind, listening)
	if !listening {
		return
	}
	// A notification for a node the tree does not hold (an announcement for
	// the window, or one for a node a swapped tree dropped) goes to the window's
	// root, the element UI Automation knows the window by.
	id := n.Node
	if _, known := b.p.Node(id); id == 0 || !known {
		id = b.p.Root()
	}
	reg.Lock()
	_, held := b.elems[id]
	reg.Unlock()
	e := b.acquire(id)
	if e == nil {
		return
	}
	defer e.release()
	if !held {
		// No client has read this element yet, so its creation snapshot is the
		// state after the change and would hide it: report every state.
		reg.Lock()
		e.snap = nil
		reg.Unlock()
	}
	prov := e.slot(kSimple)
	if probeOn("hostraise") {
		slotp := w32.AllocOS(8)
		hr := w32.UiaHostProviderFromHwnd(b.host.HWND, slotp)
		hp := w32.Load[uintptr](slotp)
		probeLog("hostraise UiaHostProviderFromHwnd -> %#x %#x", uint32(hr), hp)
		if hp != 0 {
			prov = hp
		}
	}
	probeLog("raising node=%d", id)
	// An announcement carries its own text and needs no node in the tree.
	node, ok := b.p.Node(id)
	if !ok && n.Kind != a11y.NotifyAnnounce {
		return
	}
	switch n.Kind {
	case a11y.NotifyFocus:
		lg("UiaRaiseAutomationEvent", w32.UiaRaiseAutomationEvent(prov, evFocusChanged))
	case a11y.NotifyName:
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propName, w32.Variant{}, w32.VariantBSTR(name(&node, e.ctx(&node)))))
	case a11y.NotifyValue:
		if node.HasRange() {
			lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propRangeValue, w32.Variant{}, w32.VariantR8(*node.Number)))
		} else {
			lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propValueValue, w32.Variant{}, w32.VariantBSTR(valueText(&node))))
		}
	case a11y.NotifyStates:
		b.raiseStates(e, &node)
	case a11y.NotifySelection:
		if node.States.Has(a11y.StateSelected) {
			lg("UiaRaiseAutomationEvent", w32.UiaRaiseAutomationEvent(prov, evSelected))
		}
	case a11y.NotifyStructure:
		var rid []int32
		if !e.isRoot() {
			rid = []int32{3, b.runtimeIndex(id)}
		}
		const childrenInvalidated = 2
		lg("UiaRaiseStructureChanged", w32.UiaRaiseStructureChanged(prov, childrenInvalidated, rid))
	case a11y.NotifyAnnounce:
		// ImportantMostRecent interrupts; All queues behind what is spoken.
		const kindOther, importantMostRecent, all = 4, 1, 2
		proc := int32(all)
		if n.Priority == a11y.PriorityAssertive {
			proc = importantMostRecent
		}
		probeLog("calling UiaRaiseNotification text=%q", n.Text)
		lg("UiaRaiseNotification", w32.UiaRaiseNotification(prov, kindOther, proc, n.Text, "announcement"))
	}
}

// stateSnap is the state-derived property values last reported for a node, so
// a state notification raises a change only for what changed.
type stateSnap struct {
	enabled, focused, selected bool
	toggle, expand             int32
	pats                       patterns
}

func snapOf(n *a11y.Node) stateSnap {
	return stateSnap{enabled: !n.States.Has(a11y.StateDisabled), focused: n.States.Has(a11y.StateFocused),
		selected: n.States.Has(a11y.StateSelected), toggle: toggleState(n), expand: expandState(n), pats: patternsOf(n)}
}

func (b *Bridge) raiseStates(e *elem, n *a11y.Node) {
	cur := snapOf(n)
	reg.Lock()
	old := e.snap
	e.snap = &cur
	reg.Unlock()
	prov := e.slot(kSimple)
	first := old == nil
	differs := func(f func(o *stateSnap) bool) bool { return first || f(old) }
	if differs(func(o *stateSnap) bool { return o.enabled != cur.enabled }) {
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propEnabled, w32.Variant{}, w32.VariantBool(cur.enabled)))
	}
	if differs(func(o *stateSnap) bool { return o.focused != cur.focused }) {
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propHasFocus, w32.Variant{}, w32.VariantBool(cur.focused)))
	}
	if cur.pats.has(patToggleBit) && differs(func(o *stateSnap) bool { return o.toggle != cur.toggle }) {
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propToggle, w32.Variant{}, w32.VariantI4(cur.toggle)))
	}
	if cur.pats.has(patExpandBit) && differs(func(o *stateSnap) bool { return o.expand != cur.expand }) {
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propExpand, w32.Variant{}, w32.VariantI4(cur.expand)))
	}
	if cur.pats.has(patSelItemBit) && differs(func(o *stateSnap) bool { return o.selected != cur.selected }) {
		lg("UiaRaisePropertyChanged", w32.UiaRaisePropertyChanged(prov, propSelected, w32.Variant{}, w32.VariantBool(cur.selected)))
		if cur.selected {
			lg("UiaRaiseAutomationEvent", w32.UiaRaiseAutomationEvent(prov, evSelected))
		}
	}
}

// raising is true while an event is being raised, so diagnostics can answer
// differently to the calls UI Automation makes during a raise.
var raising atomic.Bool

// lg logs the result of a UiaRaise* call when the diagnostics are on.
func lg(name string, r w32.HRESULT) w32.HRESULT {
	probeLog("%s -> %#x", name, uint32(r))
	return r
}
