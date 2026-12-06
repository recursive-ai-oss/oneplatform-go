//go:build windows

package windows

import (
	"time"
	"unicode/utf16"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// clipboard is the system clipboard. Windows has no primary selection.
type clipboard struct{ b *be }

func (c *clipboard) release() {}

// Supports reports that only the clipboard (0) exists.
func (c *clipboard) Supports(sel int) bool { return sel == 0 }

// open takes the clipboard for the control window, retrying while another
// program holds it (https://learn.microsoft.com/windows/win32/dataxchg/using-the-clipboard).
func (c *clipboard) open() bool {
	for i := 0; i < 20; i++ {
		if w32.OpenClipboard(c.b.ctl) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// SetText replaces the clipboard with CF_UNICODETEXT.
func (c *clipboard) SetText(sel int, text string) bool {
	if sel != 0 || len(text) > maxClipText {
		return false
	}
	ok := false
	c.b.do(func() {
		u16 := utf16.Encode([]rune(toCRLF(text)))
		u16 = append(u16, 0)
		raw := make([]byte, len(u16)*2)
		for i, v := range u16 {
			raw[2*i], raw[2*i+1] = byte(v), byte(v>>8)
		}
		if !c.open() {
			return
		}
		defer w32.CloseClipboard()
		if !w32.EmptyClipboard() {
			return
		}
		ok = w32.SetClipboardBytes(w32.CF_UNICODETEXT, raw)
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
	c.b.do(func() {
		if !c.open() {
			return
		}
		defer w32.CloseClipboard()
		out = decodeUTF16Text(w32.ClipboardBytes(w32.CF_UNICODETEXT))
	})
	return out, nil
}

// Offered lists the clipboard's text format as a MIME type when it holds text.
func (c *clipboard) Offered(sel int) ([]string, error) {
	var out []string
	if sel != 0 {
		return nil, nil
	}
	c.b.do(func() {
		if !c.open() {
			return
		}
		defer w32.CloseClipboard()
		for _, f := range w32.ClipboardFormats() {
			if f == w32.CF_UNICODETEXT {
				out = append(out, "text/plain;charset=utf-8", "text/plain")
				return
			}
		}
	})
	return out, nil
}
