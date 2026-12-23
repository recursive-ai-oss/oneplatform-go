//go:build windows

package windows

// The clipboard's formats other than plain text
// (https://learn.microsoft.com/windows/win32/dataxchg/clipboard-formats,
// https://learn.microsoft.com/windows/win32/shell/clipboard).

import (
	"bytes"
	"maps"
	"mime"
	"slices"
	"strings"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

const (
	mimePNG = "image/png"

	cfDIB   = 8
	cfDIBV5 = 17
)

func pngFormat() uint32 { return w32.RegisterClipboardFormat("PNG") }

// mediaName drops the parameters of the names whose format says them itself.
func mediaName(name string) string {
	if t, _, err := mime.ParseMediaType(name); err == nil {
		switch t {
		case dragdrop.HTML, dragdrop.URIList, mimePNG:
			return t
		}
	}
	return name
}

type block struct {
	format uint32
	data   []byte
}

// blocks lays data out in clipboard formats, the richer before the plainer,
// or returns false when a format cannot be made.
func blocks(data map[string][]byte) ([]block, bool) {
	var out []block
	add := func(format uint32, b []byte) { out = append(out, block{format, b}) }
	for _, m := range slices.Sorted(maps.Keys(data)) {
		b := data[m]
		switch mediaName(m) {
		case backend.TextMIME:
			add(uint32(w32.CF_UNICODETEXT), dragdrop.UTF16Bytes(toCRLF(string(b))))
		case dragdrop.HTML:
			add(uint32(htmlFormat()), dragdrop.CFHTML(b))
		case dragdrop.URIList:
			files, urls := dragdrop.ParseURIList(b)
			if len(files) > 0 {
				add(uint32(w32.CFHDrop), dragdrop.DropFiles(files))
			}
			if len(urls) > 0 {
				add(uint32(urlFormat()), dragdrop.UTF16Bytes(urls[0]))
			}
			// The formats above hold files and one address; a list with
			// more is kept whole under its own name too.
			if len(urls) > 1 || len(urls) > 0 && len(files) > 0 || len(files)+len(urls) == 0 {
				add(w32.RegisterClipboardFormat(dragdrop.URIList), b)
			}
		case mimePNG:
			add(pngFormat(), b)
			// A picture too large or damaged goes as PNG alone.
			if dib, err := dragdrop.PNGToDIBV5(b, backend.MaxClipboardData); err == nil {
				add(cfDIBV5, dib)
			}
		default:
			add(w32.RegisterClipboardFormat(m), b)
		}
	}
	for _, b := range out {
		if b.format == 0 || len(b.data) == 0 {
			return nil, false
		}
	}
	return out, true
}

// SetData implements [backend.DataClipboard].
func (c *clipboard) SetData(sel int, data map[string][]byte) bool {
	if sel != 0 {
		return false
	}
	// Laid out before the clipboard is taken, so it is not held for the work.
	list, ok := blocks(data)
	if !ok {
		return false
	}
	ok = false
	c.with(func() {
		if !w32.EmptyClipboard() {
			return
		}
		for _, b := range list {
			if !w32.SetClipboardBytes(b.format, b.data) {
				// Part of a write is not offered.
				w32.EmptyClipboard()
				return
			}
		}
		ok = true
	})
	return ok
}

// GetData implements [backend.DataClipboard].
func (c *clipboard) GetData(sel int, name string) ([]byte, error) {
	if sel != 0 {
		return nil, nil
	}
	name = mediaName(name)
	var raw []byte
	// dib is set when raw is a bitmap still to be made a PNG.
	var dib bool
	c.with(func() {
		switch name {
		case backend.TextMIME:
			// Text is under CF_UNICODETEXT, not under a format of its name.
			if s := decodeUTF16Text(w32.ClipboardBytes(w32.CF_UNICODETEXT)); s != "" {
				raw = []byte(s)
			}
		case dragdrop.HTML:
			if f, ok := dragdrop.ParseCFHTML(w32.ClipboardBytes(uint32(htmlFormat()))); ok {
				raw = f
			}
		case dragdrop.URIList:
			raw = uriList()
		case mimePNG:
			if raw = w32.ClipboardBytes(pngFormat()); bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
				return
			}
			raw = nil
			// The one the program wrote is listed before the one Windows
			// makes from it.
			for _, f := range w32.ClipboardFormats() {
				if f == cfDIB || f == cfDIBV5 {
					raw, dib = w32.ClipboardBytes(f), true
					break
				}
			}
		default:
			raw = w32.ClipboardBytes(w32.RegisterClipboardFormat(name))
		}
	})
	if dib && raw != nil {
		// A bitmap that cannot be read is no picture.
		raw, _ = dragdrop.DIBToPNG(raw, backend.MaxClipboardData)
	}
	return raw, nil
}

// uriList reads the open clipboard's list of addresses: as written under its
// own name, else its files, else its one address.
func uriList() []byte {
	if b := w32.ClipboardBytes(w32.RegisterClipboardFormat(dragdrop.URIList)); b != nil {
		return b
	}
	var list strings.Builder
	for _, p := range dragdrop.ParseDropFiles(w32.ClipboardBytes(uint32(w32.CFHDrop))) {
		list.WriteString(fileURI(p) + "\r\n")
	}
	if list.Len() == 0 {
		if u := dragdrop.UTF16String(w32.ClipboardBytes(uint32(urlFormat()))); u != "" {
			list.WriteString(u + "\r\n")
		}
	}
	if list.Len() == 0 {
		return nil
	}
	return []byte(list.String())
}

// Offered lists the media types the clipboard's formats stand for.
func (c *clipboard) Offered(sel int) ([]string, error) {
	var out []string
	if sel != 0 {
		return nil, nil
	}
	add := func(names ...string) {
		for _, n := range names {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	c.with(func() {
		for _, f := range w32.ClipboardFormats() {
			switch f {
			case uint32(w32.CF_UNICODETEXT):
				add(backend.TextMIME, "text/plain")
			case uint32(htmlFormat()):
				add(dragdrop.HTML)
			case uint32(w32.CFHDrop), uint32(urlFormat()):
				add(dragdrop.URIList)
			case pngFormat(), cfDIB, cfDIBV5:
				add(mimePNG)
			default:
				if n := w32.ClipboardFormatName(f); strings.Contains(n, "/") {
					add(n)
				}
			}
		}
	})
	return out, nil
}

var _ backend.DataClipboard = (*clipboard)(nil)
