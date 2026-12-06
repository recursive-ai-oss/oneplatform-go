//go:build js && wasm

package jsbackend

import (
	"syscall/js"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// clip is the browser clipboard. Reads are synchronous in this API but the
// browser's are not, so the text a program reads is the last text it wrote or
// the last text the user pasted into the page (a paste event carries it,
// Clipboard API and events 4); the page never reads the system clipboard
// unprompted.
type clip struct {
	b    *be
	text string
}

var _ backend.Clipboard = (*clip)(nil)

func (c *clip) Supports(sel int) bool { return sel == 0 }

func (c *clip) SetText(sel int, text string) bool {
	if sel != 0 || len(text) > MaxClipboardBytes {
		return false
	}
	api := js.Global().Get("navigator").Get("clipboard")
	if !api.Truthy() || api.Get("writeText").Type() != js.TypeFunction {
		return false
	}
	c.b.mu.Lock()
	c.text = text
	c.b.mu.Unlock()
	swallow(api.Call("writeText", text), "warn", "clipboard write refused", nil)
	return true
}

func (c *clip) GetText(sel int) (string, error) {
	if sel != 0 {
		return "", nil
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	return c.text, nil
}

func (c *clip) Offered(sel int) ([]string, error) {
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	if sel != 0 || c.text == "" {
		return nil, nil
	}
	return []string{"text/plain"}, nil
}

// paste takes the text of a paste event.
func (c *clip) paste(e js.Value) {
	data := e.Get("clipboardData")
	if !data.Truthy() {
		return
	}
	t := clipText(data.Call("getData", "text/plain").String(), MaxClipboardBytes)
	c.b.mu.Lock()
	c.text = t
	c.b.mu.Unlock()
}
