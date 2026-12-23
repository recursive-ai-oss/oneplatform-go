//go:build js && wasm

package jsbackend

import (
	"maps"
	"slices"
	"syscall/js"

	"recursiveai.org/go/oneplatform/internal/backend"
)

// The types every browser's ClipboardItem takes (Clipboard API and events,
// "mandatory data types").
const (
	mimeHTML = "text/html"
	mimePNG  = "image/png"
)

// clip is the browser clipboard. Reads are synchronous in this API but the
// browser's are not, so what a program reads is what it last wrote or what the
// user last pasted into the page (a paste event carries it, Clipboard API and
// events 4); the page never reads the system clipboard unprompted.
type clip struct {
	b *be
	// items and writes are guarded by b.mu. writes counts the contents taken,
	// so a picture read late does not join newer ones.
	items  map[string][]byte
	writes int
}

var _ backend.DataClipboard = (*clip)(nil)

func (c *clip) Supports(sel int) bool { return sel == 0 }

func (c *clip) take(items map[string][]byte) int {
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	c.items = items
	c.writes++
	return c.writes
}

func clipboardAPI(method string) (js.Value, bool) {
	api := js.Global().Get("navigator").Get("clipboard")
	return api, api.Truthy() && api.Get(method).Type() == js.TypeFunction
}

func (c *clip) SetText(sel int, text string) bool {
	if sel != 0 || len(text) > MaxClipboardBytes {
		return false
	}
	api, ok := clipboardAPI("writeText")
	if !ok {
		return false
	}
	c.take(map[string][]byte{backend.TextMIME: []byte(text)})
	swallow(api.Call("writeText", text), "warn", "clipboard write refused", nil)
	return true
}

// SetData writes text, HTML and PNG to the system clipboard and keeps every
// item for the page. It reports false when the browser cannot write them.
func (c *clip) SetData(sel int, items map[string][]byte) bool {
	if sel != 0 {
		return false
	}
	kept := make(map[string][]byte, len(items))
	for m, b := range items {
		kept[m] = slices.Clone(b)
	}
	blobs := map[string]any{}
	for m, typ := range map[string]string{backend.TextMIME: "text/plain", mimeHTML: mimeHTML, mimePNG: mimePNG} {
		if b, ok := kept[m]; ok {
			array := js.Global().Get("Uint8Array").New(len(b))
			js.CopyBytesToJS(array, b)
			blobs[typ] = js.Global().Get("Blob").New([]any{array}, map[string]any{"type": typ})
		}
	}
	if len(blobs) > 0 {
		api, ok := clipboardAPI("write")
		item := js.Global().Get("ClipboardItem")
		if !ok || item.Type() != js.TypeFunction {
			return false
		}
		swallow(api.Call("write", []any{item.New(blobs)}), "warn", "clipboard write refused", nil)
	}
	c.take(kept)
	return true
}

func (c *clip) GetData(sel int, mime string) ([]byte, error) {
	if sel != 0 {
		return nil, nil
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	return slices.Clone(c.items[mime]), nil
}

func (c *clip) GetText(sel int) (string, error) {
	b, err := c.GetData(sel, backend.TextMIME)
	return string(b), err
}

func (c *clip) Offered(sel int) ([]string, error) {
	if sel != 0 {
		return nil, nil
	}
	c.b.mu.Lock()
	defer c.b.mu.Unlock()
	var out []string
	for _, m := range slices.Sorted(maps.Keys(c.items)) {
		if m == backend.TextMIME {
			m = "text/plain"
		}
		out = append(out, m)
	}
	return out, nil
}

// paste takes what a paste event carries: its text, its HTML and its first
// PNG, which the browser hands over later.
func (c *clip) paste(e js.Value) {
	data := e.Get("clipboardData")
	if !data.Truthy() {
		return
	}
	items := map[string][]byte{}
	if t := clipText(data.Call("getData", "text/plain").String(), MaxClipboardBytes); t != "" {
		items[backend.TextMIME] = []byte(t)
	}
	if h := data.Call("getData", mimeHTML).String(); h != "" && len(h) <= backend.MaxClipboardData {
		items[mimeHTML] = []byte(h)
	}
	write := c.take(items)
	files := data.Get("files")
	if !files.Truthy() {
		return
	}
	for i := range min(files.Length(), 64) {
		f := files.Index(i)
		if f.Get("type").String() == mimePNG && f.Get("size").Int() <= backend.MaxClipboardData {
			c.readPicture(f, write)
			return
		}
	}
}

func (c *clip) readPicture(file js.Value, write int) {
	var done, failed js.Func
	release := func() { done.Release(); failed.Release() }
	done = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer release()
		array := js.Global().Get("Uint8Array").New(args[0])
		if n := array.Length(); n <= backend.MaxClipboardData {
			b := make([]byte, n)
			js.CopyBytesToGo(b, array)
			c.b.mu.Lock()
			if c.writes == write {
				c.items[mimePNG] = b
			}
			c.b.mu.Unlock()
			c.b.Wake()
		}
		return nil
	})
	failed = js.FuncOf(func(js.Value, []js.Value) any { release(); return nil })
	file.Call("arrayBuffer").Call("then", done, failed)
}
