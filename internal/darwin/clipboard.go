//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"errors"
	"slices"
	"strings"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// Bounds on what is read from the pasteboard, which other programs fill.
const (
	maxClipText  = 4 << 20
	maxClipData  = 64 << 20
	maxClipTypes = 256
	maxClipItems = 4096
	maxClipURL   = 32 << 10
)

// Uniform type identifiers (UTCoreTypes.h) of the media types carried under a
// system name; other media types are used as pasteboard types as they are.
var pasteboardTypes = map[string]string{
	"text/plain": "public.utf8-plain-text", "text/plain;charset=utf-8": "public.utf8-plain-text",
	"text/html": "public.html", "image/png": "public.png", "image/tiff": "public.tiff",
}

const (
	typeText    = "public.utf8-plain-text"
	typeFileURL = "public.file-url"
	uriList     = "text/uri-list"
)

// pasteboardType is the pasteboard type of a media type: a system name where
// there is one, else the identifier the system derives from the media type,
// which other programs can map back.
func pasteboardType(mime string) string {
	if t, ok := pasteboardTypes[mime]; ok {
		return t
	}
	t := ns.Send(ns.Class("UTType"), "typeWithMIMEType:", ns.String(mime))
	if id, err := ns.GoString(ns.Send(t, "identifier"), 1024); err == nil && id != "" {
		return id
	}
	return mime
}

// mediaType is the media type of a pasteboard type, or the type itself.
func mediaType(t string) string {
	u := ns.Send(ns.Class("UTType"), "typeWithIdentifier:", ns.String(t))
	if m, err := ns.GoString(ns.Send(u, "preferredMIMEType"), 255); err == nil && m != "" {
		return m
	}
	return t
}

// pasteboard is the general NSPasteboard, or a named one when the environment
// variable ONEPLATFORM_PASTEBOARD is set, which keeps tests off the user's
// clipboard. macOS has no primary selection.
type pasteboard struct{}

func board() ns.ID {
	if active != nil {
		if name := active.cfg.Getenv("ONEPLATFORM_PASTEBOARD"); name != "" {
			return ns.Send(ns.Class("NSPasteboard"), "pasteboardWithName:", ns.String(name))
		}
	}
	return ns.Send(ns.Class("NSPasteboard"), "generalPasteboard")
}

func (pasteboard) Supports(sel int) bool { return sel == 0 }

func (pasteboard) SetText(sel int, text string) bool {
	if sel != 0 || len(text) > maxClipText || !ns.IsMainThread() {
		return false
	}
	var ok bool
	ns.Pool(func() {
		p := board()
		ns.Send(p, "clearContents")
		ok = ns.Bool(p, "setString:forType:", ns.String(text), ns.String(typeText))
	})
	return ok
}

func (pasteboard) GetText(sel int) (string, error) {
	if sel != 0 || !ns.IsMainThread() {
		return "", nil
	}
	var text string
	ns.Pool(func() {
		// Text beyond the limit reads as absent.
		text, _ = ns.GoString(ns.Send(board(), "stringForType:", ns.String(typeText)), maxClipText)
	})
	return text, nil
}

// types lists the pasteboard's types, at most maxClipTypes.
func types(p ns.ID) []string {
	a := ns.Send(p, "types")
	var out []string
	for i, n := uintptr(0), min(ns.Send(a, "count"), maxClipTypes); i < n; i++ {
		if s, err := ns.GoString(ns.Send(a, "objectAtIndex:", i), 1024); err == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Offered lists the media types on the pasteboard; types without one are
// listed under their own name.
func (pasteboard) Offered(sel int) ([]string, error) {
	if sel != 0 || !ns.IsMainThread() {
		return nil, nil
	}
	var out []string
	add := func(m string) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	ns.Pool(func() {
		for _, t := range types(board()) {
			switch t {
			case typeText:
				add("text/plain;charset=utf-8")
				add("text/plain")
			case typeFileURL:
				add(uriList)
			default:
				add(mediaType(t))
			}
		}
	})
	return out, nil
}

// SetData replaces the pasteboard's contents with data under media types. A
// text/uri-list of file URIs becomes one pasteboard item per file.
func (pasteboard) SetData(sel int, items map[string][]byte) error {
	if sel != 0 || !ns.IsMainThread() {
		return errors.New("oneplatform: no such selection")
	}
	var err error
	ns.Pool(func() {
		first := ns.Send(ns.New("NSPasteboardItem"), "autorelease")
		mimes := make([]string, 0, len(items))
		for m := range items {
			mimes = append(mimes, m)
		}
		slices.Sort(mimes)
		for _, m := range mimes {
			if m == uriList {
				continue
			}
			if !ns.Bool(first, "setData:forType:", ns.Data(items[m]), ns.String(pasteboardType(m))) {
				err = errors.New("oneplatform: the pasteboard refused the type " + m)
				return
			}
		}
		var files []string
		for _, line := range strings.Split(string(items[uriList]), "\n") {
			// RFC 2483: lines starting with # are comments.
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") && len(files) < maxClipItems {
				files = append(files, line)
			}
		}
		// The first item carries the other types beside the first file.
		list := []ns.ID{first}
		for i, u := range files {
			if i > 0 {
				list = append(list, ns.Send(ns.New("NSPasteboardItem"), "autorelease"))
			}
			ns.Send(list[i], "setString:forType:", ns.String(u), ns.String(typeFileURL))
		}
		p := board()
		ns.Send(p, "clearContents")
		if !ns.Bool(p, "writeObjects:", ns.Array(list...)) {
			err = errors.New("oneplatform: the pasteboard refused the data")
		}
	})
	return err
}

// Data returns the data of one media type, nil when the pasteboard has none.
func (pasteboard) Data(sel int, mime string) ([]byte, error) {
	if sel != 0 || !ns.IsMainThread() {
		return nil, nil
	}
	var out []byte
	var err error
	ns.Pool(func() {
		p := board()
		if mime != uriList {
			out, err = ns.GoBytes(ns.Send(p, "dataForType:", ns.String(pasteboardType(mime))), maxClipData)
			return
		}
		a := ns.Send(p, "pasteboardItems")
		var b strings.Builder
		for i, n := uintptr(0), min(ns.Send(a, "count"), maxClipItems); i < n; i++ {
			it := ns.Send(a, "objectAtIndex:", i)
			u, e := ns.GoString(ns.Send(it, "stringForType:", ns.String(typeFileURL)), maxClipURL)
			if e == nil && u != "" && b.Len()+len(u) <= maxClipData {
				b.WriteString(u + "\r\n")
			}
		}
		if b.Len() > 0 {
			out = []byte(b.String())
		}
	})
	if errors.Is(err, ns.ErrTooLarge) {
		return nil, errors.New("oneplatform: clipboard data larger than the limit")
	}
	return out, err
}
