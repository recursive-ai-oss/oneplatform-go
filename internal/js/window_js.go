//go:build js && wasm

package jsbackend

import (
	"math"
	"strconv"
	"unicode/utf16"

	"syscall/js"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"
)

// window is the page's one window: a canvas.
type window struct {
	b      *be
	id     event.WindowID
	canvas js.Value
	doc    js.Value
	glob   js.Value

	ctx2d                      js.Value // created on the first Present
	scratch                    []byte
	software                   bool
	acceptDrops, dropListening bool
	dragged                    *pageDrag

	// State below is guarded by b.mu.
	title                      string
	scale                      float64
	lw, lh                     int // content size in CSS pixels
	focused                    bool
	fullscreen, wantFullscreen bool
	locked, wantLock           bool
	hidden                     bool
	cursor                     backend.Cursor
	textActive                 bool
	input                      js.Value
	composing                  bool
	touches                    map[int]int // pointerId -> contact number
	px, py                     float32
	closed                     bool
	listeners                  []listener
}

type listener struct {
	target js.Value
	typ    string
	fn     js.Func
	cap    bool
}

func newWindow(b *be, spec backend.WindowSpec) (*window, error) {
	g := js.Global()
	doc := g.Get("document")
	canvas := doc.Call("getElementById", b.canvasID)
	if !canvas.Truthy() {
		return nil, ErrNoCanvas
	}
	w := &window{b: b, id: spec.ID, canvas: canvas, doc: doc, glob: g, title: doc.Get("title").String(),
		software: spec.SoftwareSurface, touches: map[int]int{}}
	if spec.Title != "" {
		w.title = spec.Title
		doc.Set("title", spec.Title)
	}
	w.focused = doc.Call("hasFocus").Bool()
	w.scale, w.lw, w.lh = pageMetrics()
	w.applySize()
	// The canvas is black until something is drawn, and takes touches for
	// itself rather than scrolling the page.
	st := canvas.Get("style")
	st.Set("touchAction", "none")
	if st.Get("backgroundColor").String() == "" {
		st.Set("backgroundColor", "#000")
	}
	w.attach()
	return w, nil
}

// pageMetrics reads the device pixel ratio and the visible page size in CSS
// pixels.
func pageMetrics() (scale float64, w, h int) {
	g := js.Global()
	scale = g.Get("devicePixelRatio").Float()
	if !(scale > 0) || math.IsInf(scale, 0) {
		scale = 1
	}
	return scale, g.Get("innerWidth").Int(), g.Get("innerHeight").Int()
}

// applySize makes the canvas backing store match the page in device pixels.
func (w *window) applySize() {
	w.b.mu.Lock()
	pw, ph := int(math.Round(float64(w.lw)*w.scale)), int(math.Round(float64(w.lh)*w.scale))
	w.b.mu.Unlock()
	// Assigning either dimension clears the canvas (HTML 4.12.5.1), so only
	// change what differs.
	if w.canvas.Get("width").Int() != pw {
		w.canvas.Set("width", pw)
	}
	if w.canvas.Get("height").Int() != ph {
		w.canvas.Set("height", ph)
	}
}

// on registers a listener the window removes when it closes.
func (w *window) on(target js.Value, typ string, capture bool, fn func(e js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			fn(args[0])
		}
		return nil
	})
	target.Call("addEventListener", typ, f, map[string]any{"capture": capture})
	w.b.mu.Lock()
	w.listeners = append(w.listeners, listener{target, typ, f, capture})
	w.b.mu.Unlock()
}

// onActive is on with a non-passive listener, for handlers that cancel the
// default action.
func (w *window) onActive(target js.Value, typ string, fn func(e js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			fn(args[0])
		}
		return nil
	})
	target.Call("addEventListener", typ, f, map[string]any{"passive": false})
	w.b.mu.Lock()
	w.listeners = append(w.listeners, listener{target, typ, f, false})
	w.b.mu.Unlock()
}

func (w *window) tgt() event.Target { return event.Target{Window: w.id} }

func (w *window) attach() {
	g, d, c := w.glob, w.doc, w.canvas
	w.on(g, "resize", false, func(js.Value) { w.refresh() })
	w.watchScale()
	w.on(g, "focus", false, func(js.Value) { w.setFocus(true) })
	w.on(g, "blur", false, func(js.Value) { w.setFocus(false) })
	w.on(d, "fullscreenchange", false, func(js.Value) { w.fullscreenChanged() })
	w.on(d, "fullscreenerror", false, func(js.Value) {
		w.b.mu.Lock()
		w.wantFullscreen = false
		w.b.mu.Unlock()
	})
	w.on(d, "pointerlockchange", false, func(js.Value) { w.lockChanged() })
	w.on(d, "pointerlockerror", false, func(js.Value) {
		w.b.mu.Lock()
		w.wantLock, w.locked = false, false
		w.b.mu.Unlock()
	})
	w.on(g, "keydown", true, func(e js.Value) { w.key(e, true) })
	w.on(g, "keyup", true, func(e js.Value) { w.key(e, false) })
	w.on(g, "paste", true, func(e js.Value) { w.b.clip.paste(e) })
	w.pointerHandlers(c)
}

// watchScale re-arms a media query on the current device pixel ratio, the
// documented way to hear that it changed (CSSOM View, Window.devicePixelRatio).
func (w *window) watchScale() {
	mq := w.glob.Call("matchMedia", "(resolution: "+strconv.FormatFloat(w.glob.Get("devicePixelRatio").Float(), 'f', -1, 64)+"dppx)")
	var f js.Func
	f = js.FuncOf(func(js.Value, []js.Value) any {
		mq.Call("removeEventListener", "change", f)
		f.Release()
		w.refresh()
		w.watchScale()
		return nil
	})
	mq.Call("addEventListener", "change", f)
}

// refresh re-reads the device pixel ratio and page size and reports changes.
func (w *window) refresh() {
	scale, lw, lh := pageMetrics()
	w.b.mu.Lock()
	if w.closed {
		w.b.mu.Unlock()
		return
	}
	scaleChanged := scale != w.scale
	sizeChanged := lw != w.lw || lh != w.lh
	w.scale, w.lw, w.lh = scale, lw, lh
	w.b.mu.Unlock()
	w.applySize()
	if scaleChanged {
		w.b.push(event.ScaleChanged{Target: w.tgt(), Scale: float32(scale)})
	}
	if sizeChanged || scaleChanged {
		w.b.push(event.Resize{Target: w.tgt(), Width: lw, Height: lh})
	}
}

func (w *window) setFocus(on bool) {
	w.b.mu.Lock()
	w.focused = on
	w.b.mu.Unlock()
	w.b.push(event.Focus{Target: w.tgt(), Focused: on})
}

func (w *window) fullscreenChanged() {
	on := w.doc.Get("fullscreenElement").Equal(w.canvas)
	w.b.mu.Lock()
	changed := w.fullscreen != on
	w.fullscreen, w.wantFullscreen = on, on
	w.b.mu.Unlock()
	if changed {
		w.b.push(event.StateChanged{Target: w.tgt(), Fullscreen: on})
	}
}

func (w *window) lockChanged() {
	on := w.doc.Get("pointerLockElement").Equal(w.canvas)
	w.b.mu.Lock()
	w.locked, w.wantLock = on, on
	w.b.mu.Unlock()
}

func (w *window) modsOf(e js.Value) keys.Modifiers {
	return modifiers(e.Get("shiftKey").Bool(), e.Get("ctrlKey").Bool(), e.Get("altKey").Bool(), e.Get("metaKey").Bool(),
		e.Call("getModifierState", "CapsLock").Bool(), e.Call("getModifierState", "NumLock").Bool())
}

// pos returns a pointer event's place in the canvas, in CSS pixels.
func (w *window) pos(e js.Value) (float32, float32) {
	r := w.canvas.Call("getBoundingClientRect")
	return finite32(e.Get("clientX").Float() - r.Get("left").Float()), finite32(e.Get("clientY").Float() - r.Get("top").Float())
}

func pointerKind(e js.Value) event.PointerKind {
	switch e.Get("pointerType").String() {
	case "touch":
		return event.PointerTouch
	case "pen":
		return event.PointerPen
	}
	return event.PointerMouse
}

func (w *window) pointerHandlers(c js.Value) {
	w.on(c, "pointerenter", false, func(e js.Value) {
		if pointerKind(e) == event.PointerTouch {
			return
		}
		x, y := w.pos(e)
		w.b.push(event.PointerInside{Target: w.tgt(), Inside: true, X: x, Y: y})
	})
	w.on(c, "pointerleave", false, func(e js.Value) {
		if pointerKind(e) == event.PointerTouch {
			return
		}
		x, y := w.pos(e)
		w.b.push(event.PointerInside{Target: w.tgt(), Inside: false, X: x, Y: y})
	})
	w.on(c, "pointermove", false, func(e js.Value) {
		kind := pointerKind(e)
		x, y := w.pos(e)
		if kind == event.PointerTouch {
			w.touch(e, event.TouchMove, x, y)
			return
		}
		w.b.mu.Lock()
		locked := w.locked || w.wantLock
		dx, dy := x-w.px, y-w.py
		w.px, w.py = x, y
		w.b.mu.Unlock()
		if locked {
			// Pointer Lock 4: while locked the position is frozen and
			// movementX/Y carry the motion.
			w.b.push(event.RelativeMotion{Target: w.tgt(), DX: finite32(e.Get("movementX").Float()), DY: finite32(e.Get("movementY").Float())})
			return
		}
		w.b.push(event.PointerMove{Target: w.tgt(), X: x, Y: y, DX: dx, DY: dy, Pointer: kind, Modifiers: w.modsOf(e)})
	})
	down := func(e js.Value, isDown bool) {
		kind := pointerKind(e)
		x, y := w.pos(e)
		if kind == event.PointerTouch {
			ph := event.TouchUp
			if isDown {
				ph = event.TouchDown
			}
			w.touch(e, ph, x, y)
			return
		}
		btn, ok := pointerButton(e.Get("button").Int())
		if !ok {
			return
		}
		if isDown {
			// Keep the stream of moves and the release even outside the canvas.
			w.canvas.Call("setPointerCapture", e.Get("pointerId"))
		}
		w.b.push(event.PointerButton{Target: w.tgt(), Button: btn, Down: isDown, X: x, Y: y, Modifiers: w.modsOf(e)})
	}
	w.on(c, "pointerdown", false, func(e js.Value) { down(e, true) })
	w.on(c, "pointerup", false, func(e js.Value) { down(e, false) })
	w.on(c, "pointercancel", false, func(e js.Value) {
		if pointerKind(e) == event.PointerTouch {
			x, y := w.pos(e)
			w.touch(e, event.TouchCancel, x, y)
		}
	})
	w.onActive(c, "wheel", func(e js.Value) {
		e.Call("preventDefault")
		dx, dy := wheelNotches(e.Get("deltaX").Float(), e.Get("deltaY").Float(), e.Get("deltaMode").Int())
		w.b.push(event.Scroll{Target: w.tgt(), DX: dx, DY: dy, Modifiers: w.modsOf(e)})
	})
	w.onActive(c, "contextmenu", func(e js.Value) { e.Call("preventDefault") })
}

// touch turns one touch pointer event into a contact phase. Contacts are
// numbered from 0, lowest free number first, for as long as they are down.
func (w *window) touch(e js.Value, ph event.TouchPhase, x, y float32) {
	pid := e.Get("pointerId").Int()
	w.b.mu.Lock()
	id, known := w.touches[pid]
	if !known {
		if ph != event.TouchDown || len(w.touches) >= maxTouches {
			w.b.mu.Unlock()
			return
		}
		used := map[int]bool{}
		for _, v := range w.touches {
			used[v] = true
		}
		for used[id] {
			id++
		}
		w.touches[pid] = id
	}
	if ph >= event.TouchUp {
		delete(w.touches, pid)
	}
	w.b.mu.Unlock()
	if ph == event.TouchDown {
		w.canvas.Call("setPointerCapture", e.Get("pointerId"))
	}
	w.b.push(event.Touch{Target: w.tgt(), Phase: ph, ID: id, X: x, Y: y, Pressure: finite32(e.Get("pressure").Float()), Pointer: pointerKind(e), Modifiers: w.modsOf(e)})
}

// key turns a keydown or keyup into a key event, and cancels the browser's own
// action for it except where the page needs it: shortcuts with Control or
// Meta (copy, paste, reload), and printable keys while a text field is
// active, whose text arrives through beforeinput.
func (w *window) key(e js.Value, down bool) {
	code := e.Get("code").String()
	k := keys.FromDOMCode(code)
	w.b.mu.Lock()
	active := w.textActive
	w.b.mu.Unlock()
	m := w.modsOf(e)
	w.b.push(event.Key{Target: w.tgt(), Key: k, Modifiers: m, Down: down, Repeat: down && e.Get("repeat").Bool()})
	if down && !e.Get("isComposing").Bool() && !m.Has(keys.Control) && !m.Has(keys.Meta) {
		printable := len([]rune(e.Get("key").String())) == 1
		if !(active && printable) {
			e.Call("preventDefault")
		}
	}
}

// --- backend.Window ---

func (w *window) Close() error {
	w.b.mu.Lock()
	if w.closed {
		w.b.mu.Unlock()
		return nil
	}
	w.closed = true
	ls := w.listeners
	w.listeners = nil
	in := w.input
	w.b.mu.Unlock()
	for _, l := range ls {
		l.target.Call("removeEventListener", l.typ, l.fn, map[string]any{"capture": l.cap})
		l.fn.Release()
	}
	if in.Truthy() {
		in.Call("remove")
	}
	w.canvas.Get("style").Set("cursor", "")
	w.b.mu.Lock()
	if w.b.win == w {
		w.b.win = nil
	}
	w.b.mu.Unlock()
	return nil
}

func (w *window) Snapshot() backend.State {
	w.b.mu.Lock()
	defer w.b.mu.Unlock()
	return backend.State{
		Title: w.title, Width: w.lw, Height: w.lh, Scale: float32(w.scale), DensityDPI: float32(96 * w.scale),
		Focused: w.focused, Fullscreen: w.wantFullscreen, CanPresentPixels: !w.software,
		CursorHidden: w.hidden || w.locked || w.wantLock, CursorLocked: w.locked || w.wantLock,
		TextInputActive: w.textActive, Decoration: backend.FrameNone, Closed: w.closed,
	}
}

func (w *window) Native() backend.Handle {
	return backend.Handle{Kind: backend.Browser, Window: uint64(w.id)}
}

func (w *window) SetTitle(title string) {
	w.b.mu.Lock()
	w.title = title
	w.b.mu.Unlock()
	w.doc.Set("title", title)
}

// SetIcon has no route: a page's icon belongs to the page's markup.
func (w *window) SetIcon([]backend.Icon, string) bool { return false }

// CanMinimize is false: a page has no way to minimize or maximize the
// browser's window, so those requests do nothing.
func (w *window) CanMinimize() bool { return false }

// CanLockCursor reports whether the browser has the Pointer Lock API, which
// some on touch devices lack.
func (w *window) CanLockCursor() bool {
	return w.canvas.Get("requestPointerLock").Type() == js.TypeFunction
}

// Resize does nothing: the canvas follows the page.
func (w *window) Resize(int, int)                 {}
func (w *window) SetSizeLimits(_, _, _, _ int)    {}
func (w *window) MoveTo(int, int) error           { return backend.ErrUnsupported }
func (w *window) Maximize()                       {}
func (w *window) Minimize()                       {}
func (w *window) StartMove()                      {}
func (w *window) StartResize(int)                 {}
func (w *window) ShowWindowMenu(int, int)         {}
func (w *window) ApplyPlacement(placement.Window) {}

func (w *window) SetKeepAbove(bool) error { return backend.ErrUnsupported }
func (w *window) Activate(string) error {
	w.canvas.Call("focus")
	return nil
}
func (w *window) SetClickThrough(bool) error  { return backend.ErrUnsupported }
func (w *window) PresentWouldBlock(bool) bool { return false }

// Restore leaves fullscreen, the one state a page can change.
func (w *window) Restore() { w.SetFullscreen(false) }

// SetFullscreen asks the browser to show the canvas fullscreen (Fullscreen API
// 4); the browser may refuse without a user gesture, and the state follows
// fullscreenchange.
func (w *window) SetFullscreen(on bool) {
	w.b.mu.Lock()
	w.wantFullscreen = on
	w.b.mu.Unlock()
	if on {
		swallow(w.canvas.Call("requestFullscreen"), "warn", "fullscreen refused", func() {
			w.b.mu.Lock()
			w.wantFullscreen = false
			w.b.mu.Unlock()
		})
		return
	}
	if w.doc.Get("fullscreenElement").Truthy() {
		swallow(w.doc.Call("exitFullscreen"), "warn", "leaving fullscreen refused", nil)
	}
}

func (w *window) SetCursor(c backend.Cursor) {
	w.b.mu.Lock()
	w.cursor = c
	hidden := w.hidden
	w.b.mu.Unlock()
	if !hidden {
		w.applyCursor()
	}
}

func (w *window) SetCursorHidden(h bool) {
	w.b.mu.Lock()
	w.hidden = h
	w.b.mu.Unlock()
	w.applyCursor()
}

func (w *window) applyCursor() {
	w.b.mu.Lock()
	hidden, c := w.hidden, w.cursor
	w.b.mu.Unlock()
	css := ""
	if c != backend.CursorDefault && c.Valid() {
		css = c.String()
	}
	if hidden {
		css = "none"
	}
	w.canvas.Get("style").Set("cursor", css)
}

// SetCursorLocked requests pointer lock on the canvas (Pointer Lock 4). The
// browser wants a user gesture and may refuse; the state follows
// pointerlockchange and pointerlockerror.
func (w *window) SetCursorLocked(on bool) {
	w.b.mu.Lock()
	w.wantLock = on
	if !on {
		w.locked = false
	}
	w.b.mu.Unlock()
	if on {
		// requestPointerLock returns a promise in current browsers and nothing
		// in older ones; swallow handles both.
		swallow(w.canvas.Call("requestPointerLock"), "error", "pointer lock refused", func() {
			w.b.mu.Lock()
			w.wantLock = false
			w.b.mu.Unlock()
		})
		return
	}
	if w.doc.Get("pointerLockElement").Truthy() {
		w.doc.Call("exitPointerLock")
	}
}

// swallow attaches a rejection handler to a value that may be a promise, so a
// refused request is not an unhandled rejection. The refusal is reported on
// the console at the given level, with the browser's reason, because a program
// that asked for the pointer lock without a user gesture wants to know why it
// did not get it; onRefuse runs on refusal.
func swallow(v js.Value, level, what string, onRefuse func()) {
	if !v.Truthy() || v.Get("catch").Type() != js.TypeFunction {
		return
	}
	var f js.Func
	f = js.FuncOf(func(_ js.Value, a []js.Value) any {
		if onRefuse != nil {
			onRefuse()
		}
		reason := ""
		if len(a) > 0 && a[0].Truthy() {
			reason = ": " + a[0].Get("name").String() + ": " + a[0].Get("message").String()
		}
		js.Global().Get("console").Call(level, "oneplatform: "+what+reason)
		f.Release()
		return nil
	})
	v.Call("catch", f)
}

// --- text input ---

func (w *window) SetTextInput(ti backend.TextInput) error {
	if !ti.Active {
		w.b.mu.Lock()
		was := w.textActive
		in := w.input
		w.textActive, w.composing = false, false
		w.input = js.Undefined()
		w.b.mu.Unlock()
		if was && in.Truthy() {
			in.Call("blur")
			in.Call("remove")
		}
		return nil
	}
	w.b.mu.Lock()
	in := w.input
	w.b.mu.Unlock()
	created := !in.Truthy()
	if created {
		in = w.makeInput()
	}
	mode, typ, hint, ac := textInputHints(ti.Keyboard, ti.ReturnKey, ti.Autocorrect)
	in.Set("type", typ)
	in.Set("inputMode", mode)
	in.Set("enterKeyHint", hint)
	in.Call("setAttribute", "autocorrect", ac)
	in.Set("spellcheck", ti.Autocorrect)
	st := in.Get("style")
	st.Set("left", itoa(ti.Area.X)+"px")
	st.Set("top", itoa(ti.Area.Y)+"px")
	st.Set("width", itoa(max(ti.Area.Width, 1))+"px")
	st.Set("height", itoa(max(ti.Area.Height, 1))+"px")
	w.b.mu.Lock()
	w.input, w.textActive = in, true
	w.b.mu.Unlock()
	if created {
		w.doc.Get("body").Call("appendChild", in)
	}
	if !in.Equal(w.doc.Get("activeElement")) {
		in.Call("focus", map[string]any{"preventScroll": true})
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }

// makeInput builds the hidden text field that receives the soft keyboard and
// input method. It is invisible but laid out where the program's caret is,
// so candidate windows appear beside it.
func (w *window) makeInput() js.Value {
	in := w.doc.Call("createElement", "input")
	in.Call("setAttribute", "aria-hidden", "true")
	in.Call("setAttribute", "autocomplete", "off")
	in.Call("setAttribute", "autocapitalize", "off")
	in.Call("setAttribute", "tabindex", "-1")
	in.Get("style").Set("cssText", "position:fixed;margin:0;padding:0;border:0;outline:0;opacity:0;background:transparent;color:transparent;caret-color:transparent;pointer-events:none;font-size:16px;z-index:-1;box-sizing:border-box")
	w.onActive(in, "beforeinput", w.beforeInput)
	w.on(in, "compositionstart", false, func(js.Value) {
		w.b.mu.Lock()
		w.composing = true
		w.b.mu.Unlock()
	})
	w.on(in, "compositionupdate", false, func(e js.Value) {
		text := clipText(e.Get("data").String(), maxText)
		n := len(utf16.Encode([]rune(text)))
		w.b.push(event.Composition{Target: w.tgt(), Text: text, CursorStart: n, CursorEnd: n})
	})
	w.on(in, "compositionend", false, func(e js.Value) {
		text := clipText(e.Get("data").String(), maxText)
		w.b.mu.Lock()
		w.composing = false
		w.b.mu.Unlock()
		in.Set("value", "")
		w.b.push(event.Composition{Target: w.tgt(), CursorStart: -1, CursorEnd: -1})
		if text != "" {
			w.b.push(event.Text{Target: w.tgt(), Text: text})
		}
	})
	return in
}

// beforeInput commits typed text. Composition results come through the
// composition events; anything else the field would do to itself is cancelled
// so it stays empty.
func (w *window) beforeInput(e js.Value) {
	if e.Get("inputType").String() == "insertText" && !e.Get("isComposing").Bool() {
		if d := e.Get("data"); d.Truthy() {
			w.b.push(event.Text{Target: w.tgt(), Text: clipText(d.String(), maxText)})
		}
	}
	if !e.Get("isComposing").Bool() {
		e.Call("preventDefault")
	}
}

// --- presentation ---

func (w *window) Present(f backend.Frame) error {
	if w.software {
		return backend.ErrUnsupported
	}
	if !w.ctx2d.Truthy() {
		w.ctx2d = w.canvas.Call("getContext", "2d")
		if !w.ctx2d.Truthy() {
			return backend.ErrUnsupported
		}
	}
	cw, ch := w.canvas.Get("width").Int(), w.canvas.Get("height").Int()
	imageData, u8 := js.Global().Get("ImageData"), js.Global().Get("Uint8ClampedArray")
	for _, r := range damageRects(f, cw, ch) {
		w.scratch = rgbaFromBGRA(w.scratch, f, r)
		arr := u8.New(len(w.scratch))
		js.CopyBytesToJS(arr, w.scratch)
		w.ctx2d.Call("putImageData", imageData.New(arr, r.w, r.h), r.x, r.y)
	}
	return nil
}
