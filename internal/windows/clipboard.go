//go:build windows

package windows

import (
	"time"

	"recursiveai.org/go/oneplatform/internal/dragdrop"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// clipboard is the system clipboard. Windows has no primary selection.
type clipboard struct{ b *be }

func (c *clipboard) release() {}

// Supports reports that only the clipboard (0) exists.
func (c *clipboard) Supports(sel int) bool { return sel == 0 }

// openWait is how long a call waits for a program that holds the clipboard
// open, such as a clipboard manager reading what was just written.
const openWait = time.Second

// with runs fn on the loop thread with the clipboard open for the control
// window, and reports whether it ran. Only one program has the clipboard open
// at a time (https://learn.microsoft.com/windows/win32/dataxchg/using-the-clipboard),
// so it tries again for up to openWait, waiting between tries off the loop.
func (c *clipboard) with(fn func()) bool {
	end := time.Now().Add(openWait)
	for wait := time.Millisecond; ; wait = min(2*wait, 50*time.Millisecond) {
		ran := false
		if !c.b.do(func() {
			if w32.OpenClipboard(c.b.ctl) {
				defer w32.CloseClipboard()
				fn()
				ran = true
			}
		}) {
			return false
		}
		if ran || time.Now().After(end) {
			return ran
		}
		time.Sleep(wait)
	}
}

// SetText replaces the clipboard with CF_UNICODETEXT.
func (c *clipboard) SetText(sel int, text string) bool {
	if sel != 0 || len(text) > maxClipText {
		return false
	}
	raw := dragdrop.UTF16Bytes(toCRLF(text))
	ok := false
	c.with(func() {
		ok = w32.EmptyClipboard() && w32.SetClipboardBytes(w32.CF_UNICODETEXT, raw)
	})
	return ok
}

// GetText returns the clipboard's text up to its first NUL; text over the
// limit reads as empty.
func (c *clipboard) GetText(sel int) (string, error) {
	var out string
	if sel != 0 {
		return "", nil
	}
	c.with(func() { out = decodeUTF16Text(w32.ClipboardBytes(w32.CF_UNICODETEXT)) })
	return out, nil
}
