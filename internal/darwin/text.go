//go:build darwin && !ios && arm64

package darwin

import (
	"unicode/utf16"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/placement"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// maxIMEText bounds the text an input method may hand over at once, in bytes.
const maxIMEText = 64 << 10

// inputString reads the NSString or NSAttributedString an input method passes.
func inputString(obj ns.ID) string {
	if obj == 0 {
		return ""
	}
	if ns.Bool(obj, "isKindOfClass:", ns.Class("NSAttributedString")) {
		obj = ns.Send(obj, "string")
	}
	s, err := ns.GoString(obj, maxIMEText)
	if err != nil {
		return ""
	}
	return s
}

// ime reports an event of the input method. While a key is being handled the
// events are held back, so that the key can be reported first or not at all.
func (w *win) ime(e event.Event) {
	if w.collecting {
		w.imeEvents = append(w.imeEvents, e)
		return
	}
	w.b.emit(e)
}

func (w *win) keyDown(ev ns.ID) {
	k, flags := keyOf(ev), eventFlags(ev)
	repeat := ns.Bool(ev, "isARepeat")
	if !w.textActive {
		w.keyEvent(k, true, repeat, flags)
		// AppKit composes dead keys only through the text input system; what
		// it reports here is the text of this key alone.
		text, _ := ns.GoString(ns.Send(ev, "characters"), maxIMEText)
		if t, ok := keys.MacTypedText(text, keys.ModifiersFromMac(flags)); ok {
			w.b.emit(event.Text{Target: w.target(), Text: t})
		}
		return
	}
	composing := w.marked != ""
	w.collecting, w.imeEvents = true, nil
	ns.Send(w.view, "interpretKeyEvents:", ns.Array(ev))
	w.collecting = false
	held := w.imeEvents
	w.imeEvents = nil
	if w.closed {
		return
	}
	// A key the input method used for its composition is not the program's.
	for _, e := range held {
		if c, ok := e.(event.Composition); ok && c.Text != "" {
			composing = true
		}
	}
	if !composing {
		w.keyEvent(k, true, repeat, flags)
	}
	for _, e := range held {
		w.b.emit(e)
	}
}

func (w *win) endComposition() {
	if w.marked == "" {
		return
	}
	w.marked = ""
	w.ime(event.Composition{Target: w.target(), CursorStart: -1, CursorEnd: -1})
}

// insertText is the input method's finished text.
func (w *win) insertText(s string) {
	w.endComposition()
	if t, ok := keys.MacTypedText(s, 0); ok {
		w.ime(event.Text{Target: w.target(), Text: t})
	}
}

// setMarked is the composition with the selected range inside it, in UTF-16
// code units.
func (w *win) setMarked(s string, sel ns.Range) {
	if s == "" {
		w.endComposition()
		return
	}
	w.marked = s
	n := len(utf16.Encode([]rune(s)))
	start, end := -1, -1
	if sel.Location <= uintptr(n) {
		start = int(sel.Location)
		end = start + int(min(sel.Length, uintptr(n-start)))
	}
	w.ime(event.Composition{Target: w.target(), Text: s, CursorStart: start, CursorEnd: end})
}

func (w *win) markedRange() ns.Range {
	if w.marked == "" {
		return ns.Range{Location: ns.NotFound}
	}
	return ns.Range{Length: uintptr(len(utf16.Encode([]rune(w.marked))))}
}

// caretRect is the text area in screen coordinates, where the input method
// puts its candidate window.
func (w *win) caretRect() ns.Rect {
	a := w.textArea
	h := ns.GetRect(w.view, "bounds").H
	r := ns.Rect{X: float64(a.X), Y: h - float64(a.Y+a.Height), W: float64(a.Width), H: float64(a.Height)}
	r = ns.RectRect(w.view, "convertRect:toView:", r, 0)
	return ns.RectRect(w.win, "convertRectToScreen:", r)
}

// textMethods implement NSTextInputClient.
func textMethods() []ns.Method {
	return []ns.Method{
		{Sel: "insertText:replacementRange:", Types: "v@:@" + encRange, Do: on(func(w *win, c *ns.Call) {
			w.insertText(inputString(c.Int(0)))
		})},
		{Sel: "setMarkedText:selectedRange:replacementRange:", Types: "v@:@" + encRange + encRange, Do: on(func(w *win, c *ns.Call) {
			w.setMarked(inputString(c.Int(0)), ns.Range{Location: c.Int(1), Length: c.Int(2)})
		})},
		{Sel: "unmarkText", Types: "v@:", Do: on(func(w *win, _ *ns.Call) {
			// The marked text is accepted as it stands.
			if s := w.marked; s != "" {
				w.insertText(s)
			}
		})},
		{Sel: "hasMarkedText", Types: "B@:", Do: on(func(w *win, c *ns.Call) { c.ReturnBool(w.marked != "") })},
		{Sel: "markedRange", Types: encRange + "@:", Do: on(func(w *win, c *ns.Call) { c.ReturnRange(w.markedRange()) })},
		{Sel: "selectedRange", Types: encRange + "@:", Do: func(c *ns.Call) {
			// The program's text is its own; only the caret is known.
			c.ReturnRange(ns.Range{})
		}},
		{Sel: "attributedSubstringForProposedRange:actualRange:", Types: "@@:" + encRange + "^" + encRange, Do: func(*ns.Call) {}},
		{Sel: "validAttributesForMarkedText", Types: "@@:", Do: func(c *ns.Call) { c.Return(ns.Array()) }},
		{Sel: "firstRectForCharacterRange:actualRange:", Types: encRect + "@:" + encRange + "^" + encRange, Do: on(func(w *win, c *ns.Call) {
			ns.PutRange(c.Int(2), ns.Range{Location: c.Int(0), Length: c.Int(1)})
			c.ReturnRect(w.caretRect())
		})},
		{Sel: "characterIndexForPoint:", Types: "Q@:" + encPoint, Do: func(c *ns.Call) { c.Return(ns.NotFound) }},
		// Editing keys such as Return and the arrows reach the program as key
		// events; handling the command here also stops the alert sound.
		{Sel: "doCommandBySelector:", Types: "v@::", Do: func(*ns.Call) {}},
	}
}

// SetTextInput starts, moves or stops text input and the input method.
func (w *win) SetTextInput(ti backend.TextInput) error {
	w.do(func() {
		was := w.textActive
		w.textActive, w.textArea = ti.Active, placement.Rect(ti.Area)
		context := ns.Send(w.view, "inputContext")
		switch {
		case was && !ti.Active:
			ns.Send(context, "discardMarkedText")
			w.endComposition()
		case ti.Active:
			ns.Send(context, "invalidateCharacterCoordinates")
		}
	})
	return nil
}
