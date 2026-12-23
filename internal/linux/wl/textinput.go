//go:build linux

package wl

import (
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/internal/wayland"
)

// maxIMEString bounds one string from the input method (preedit or commit).
const maxIMEString = 64 << 10

// textInput speaks zwp_text_input_v3 for the seat: while a window wants text
// input and has keyboard focus, the compositor's input method sends composition
// and committed text, which become CompositionEvent and TextEvent.
type textInput struct {
	s    *Seat
	ti   *wayland.ZwpTextInputV3
	win  *Window // keyboard-focused window
	want *Window // window that asked for input
	rect [4]int32

	entered bool
	enabled bool
	sent    [4]int32 // the cursor rectangle last committed

	preedit      string
	preBegin     int32
	preEnd       int32
	commit       string
	shown        CompositionEvent // the pre-edit last delivered
	hasCommit    bool
	hasPreedit   bool
	deleteBefore uint32
	deleteAfter  uint32
	composing    bool

	// roundtrip calls fn once the compositor has sent everything it already
	// had for us (wl_display.sync).
	roundtrip func(fn func())
	dones     uint // counts done events, to drop an end that was overtaken
}

func (s *Seat) initTextInput() {
	g, ok := wayland.Find(s.d.globals, "zwp_text_input_manager_v3")
	if !ok {
		return
	}
	m, err := wayland.Bind[wayland.ZwpTextInputManagerV3](s.d.reg, g, 1)
	if err != nil {
		return
	}
	t := &s.ti
	t.s = s
	t.ti = m.GetTextInput(s.proxy)
	t.roundtrip = func(fn func()) { s.d.conn.Display().Sync().OnDone(func(uint32) { fn() }) }
	t.ti.OnEnter(func(*wayland.Surface) { t.entered = true; t.sync() })
	t.ti.OnLeave(func(*wayland.Surface) {
		t.entered, t.enabled = false, false
		t.endComposition()
	})
	t.ti.OnPreeditString(func(text string, b, e int32) {
		t.preedit, t.preBegin, t.preEnd, t.hasPreedit = clipString(text), b, e, true
	})
	t.ti.OnCommitString(func(text string) { t.commit, t.hasCommit = clipString(text), true })
	t.ti.OnDeleteSurroundingText(func(before, after uint32) { t.deleteBefore, t.deleteAfter = before, after })
	t.ti.OnDone(func(uint32) { t.done() })
}

func clipString(s string) string {
	if len(s) > maxIMEString {
		s = s[:maxIMEString]
		for len(s) > 0 && !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// done applies one atomic update from the input method, in the order
// text-input-unstable-v3 gives for wl_text_input.done: replace the old
// preedit with nothing, apply the commit, then show the new preedit.
func (t *textInput) done() {
	w := t.want
	if w == nil || w != t.win {
		t.reset()
		return
	}
	// Some compositors send the pre-edit again unchanged.
	b, e := clampCursor(t.preBegin, len(t.preedit)), clampCursor(t.preEnd, len(t.preedit))
	shown := CompositionEvent{Text: t.preedit, CursorStart: b, CursorEnd: e}
	if t.composing && !t.hasCommit && t.hasPreedit && shown == t.shown {
		t.dones++
		t.reset()
		return
	}
	// text-input-v3 done: the pending state replaces the current one, so a
	// done without preedit_string removes the pre-edit. Compositors that
	// bridge an older input-method protocol send that done just before the
	// one carrying the committed text, and the two must reach the program
	// together: the end waits until the compositor has nothing more queued.
	t.dones++
	if t.composing && !t.hasCommit && !(t.hasPreedit && t.preedit != "") {
		n := t.dones
		t.reset()
		t.roundtrip(func() {
			if t.dones == n {
				t.endComposition()
			}
		})
		return
	}
	if t.composing {
		t.composing = false
		w.emit(CompositionEvent{})
	}
	if t.hasCommit && t.commit != "" {
		w.emit(TextEvent{Text: t.commit})
	}
	if t.hasPreedit && t.preedit != "" {
		t.composing = true
		t.shown = shown
		w.emit(shown)
	}
	t.reset()
}

func clampCursor(c int32, n int) int {
	if c < 0 {
		return 0
	}
	if int(c) > n {
		return n
	}
	return int(c)
}

func (t *textInput) reset() {
	t.preedit, t.commit = "", ""
	t.hasCommit, t.hasPreedit = false, false
	t.deleteBefore, t.deleteAfter = 0, 0
}

func (t *textInput) endComposition() {
	if t.composing && t.win != nil {
		t.composing = false
		t.win.emit(CompositionEvent{})
	}
	t.reset()
}

func (t *textInput) focus(w *Window) { t.win = w }

func (t *textInput) forget(w *Window) {
	if t.win == w {
		t.win = nil
	}
	if t.want == w {
		t.want = nil
		t.disable()
	}
}

func (t *textInput) sync() {
	if t.ti == nil {
		return
	}
	if t.want != nil && t.entered {
		// text-input-v3: enable resets the input method's state, so it is
		// sent once, and then only what changed.
		if t.enabled && t.sent == t.rect {
			return
		}
		if !t.enabled {
			t.ti.Enable()
			t.ti.SetContentType(wayland.ZwpTextInputV3ContentHintNone, wayland.ZwpTextInputV3ContentPurposeNormal)
		}
		t.sent = t.rect
		t.ti.SetCursorRectangle(t.rect[0], t.rect[1], t.rect[2], t.rect[3])
		t.ti.Commit()
		t.enabled = true
	} else {
		t.disable()
	}
}

func (t *textInput) disable() {
	if t.ti != nil && t.enabled {
		t.ti.Disable()
		t.ti.Commit()
		t.enabled = false
	}
}

// SetTextInput says whether w wants text from an input method (on) and where
// the caret is, in the window's content coordinates, so the compositor can
// place its candidate popup. It reports false when the compositor has no
// text-input protocol.
func (s *Seat) SetTextInput(w *Window, on bool, caretX, caretY, caretW, caretH int) bool {
	t := &s.ti
	if t.ti == nil {
		return false
	}
	if on {
		l, tp, _, _ := w.Frame()
		t.want = w
		t.rect = [4]int32{int32(caretX + l), int32(caretY + tp), int32(max(caretW, 1)), int32(max(caretH, 1))}
	} else if t.want == w {
		t.want = nil
	}
	t.sync()
	return true
}
