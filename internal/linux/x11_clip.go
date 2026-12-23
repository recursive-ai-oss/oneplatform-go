//go:build linux

package linux

import (
	"bytes"
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// maxClipText bounds the text served to other clients, maxClipData the data of
// any one selection.
const (
	maxClipText = 4 << 20
	maxClipData = 64 << 20
)

// x11Clip implements the CLIPBOARD and PRIMARY selections (ICCCM section 2):
// ownership through a hidden window, conversion on request, and INCR
// transfers when the data does not fit one request.
type x11Clip struct {
	b      *x11Backend
	own    [3]map[string][]byte // what we serve, by MIME type: clipboard, primary, drag
	owned  [3]bool
	notify *x11.SelectionNotifyEvent
	incr   map[incrKey]*incrOut
	in     *incrIn
}

type incrKey struct {
	win  x11.Window
	prop x11.Atom
}

type incrOut struct {
	data []byte
	pos  int
	typ  x11.Atom
}

type incrIn struct {
	prop x11.Atom
	buf  []byte
	done bool
	fail bool
}

func newX11Clip(b *x11Backend) *x11Clip { return &x11Clip{b: b, incr: map[incrKey]*incrOut{}} }

func (c *x11Clip) selAtom(sel int) x11.Atom {
	if sel == 1 {
		return x11.AtomPrimary
	}
	if sel == selDrag {
		return c.b.atom("XdndSelection")
	}
	return c.b.atom("CLIPBOARD")
}

func (c *x11Clip) Supports(sel int) bool { return sel == 0 || sel == 1 }

func (c *x11Clip) SetText(sel int, text string) bool {
	if len(text) > maxClipText {
		return false
	}
	return c.SetData(sel, map[string][]byte{backend.TextMIME: []byte(text)})
}

// SetData takes ownership of the selection, offering each item as a target.
func (c *x11Clip) SetData(sel int, items map[string][]byte) bool {
	if !c.Supports(sel) {
		return false
	}
	b := c.b
	a := c.selAtom(sel)
	if err := b.c.SetSelectionOwner(b.helper, a, x11.CurrentTime); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	o, err := b.c.GetSelectionOwner(ctx, a)
	if err != nil || o != b.helper {
		return false
	}
	c.own[sel], c.owned[sel] = maps.Clone(items), true
	return true
}

func (c *x11Clip) selIndex(a x11.Atom) int {
	if a == x11.AtomPrimary {
		return 1
	}
	if a == c.b.atom("CLIPBOARD") {
		return 0
	}
	if a == c.b.atom("XdndSelection") {
		return selDrag
	}
	return -1
}

func (c *x11Clip) onClear(e *x11.SelectionClearEvent) {
	if i := c.selIndex(e.Selection); i >= 0 {
		c.owned[i], c.own[i] = false, nil
	}
}

// textTargets are the text conversions this client answers.
func (c *x11Clip) textTarget(t x11.Atom) bool {
	b := c.b
	return t == b.atom("UTF8_STRING") || t == x11.AtomString || t == b.atom("TEXT") ||
		t == b.atom("text/plain;charset=utf-8") || t == b.atom("text/plain")
}

func (c *x11Clip) onRequest(e *x11.SelectionRequestEvent) {
	b := c.b
	i := c.selIndex(e.Selection)
	prop := e.Property
	if prop == 0 {
		prop = e.Target
	}
	reply := func(p x11.Atom) {
		var ev [32]byte
		ev[0] = 31 // SelectionNotify
		put := func(off int, v uint32) {
			bo := b.c.Setup().ImageByteOrder == 1
			if bo {
				ev[off], ev[off+1], ev[off+2], ev[off+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
			} else {
				ev[off], ev[off+1], ev[off+2], ev[off+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
			}
		}
		put(4, uint32(e.Time))
		put(8, uint32(e.Requestor))
		put(12, uint32(e.Selection))
		put(16, uint32(e.Target))
		put(20, uint32(p))
		_ = b.c.SendEvent(false, e.Requestor, 0, ev[:])
		b.flush()
	}
	if i < 0 || !c.owned[i] {
		reply(0)
		return
	}
	text, hasText := c.own[i][backend.TextMIME]
	switch {
	case e.Target == b.atom("TARGETS"):
		targets := []x11.Atom{b.atom("TARGETS"), b.atom("TIMESTAMP")}
		if hasText {
			targets = append(targets, b.atom("UTF8_STRING"), b.atom("text/plain;charset=utf-8"), b.atom("text/plain"), x11.AtomString, b.atom("TEXT"))
		}
		for _, m := range slices.Sorted(maps.Keys(c.own[i])) {
			if m != backend.TextMIME {
				targets = append(targets, b.atom(m))
			}
		}
		b.setPropAtoms(e.Requestor, prop, x11.AtomAtom, targets...)
		reply(prop)
	case e.Target == b.atom("TIMESTAMP"):
		b.setCard32(e.Requestor, prop, x11.AtomInteger, uint32(b.now))
		reply(prop)
	case hasText && c.textTarget(e.Target):
		if e.Target == x11.AtomString {
			c.send(e.Requestor, prop, x11.AtomString, latin1(string(text)), reply)
			return
		}
		c.send(e.Requestor, prop, b.atom("UTF8_STRING"), text, reply)
	default:
		for m, data := range c.own[i] {
			if b.atom(m) == e.Target {
				c.send(e.Requestor, prop, e.Target, data, reply)
				return
			}
		}
		reply(0)
	}
}

// send puts data in the requestor's property, by INCR when it does not fit one
// request (ICCCM section 2.7.2).
func (c *x11Clip) send(w x11.Window, prop, typ x11.Atom, data []byte, reply func(x11.Atom)) {
	b := c.b
	if len(data) > b.c.MaxRequestBytes()-1024 {
		// Announce the size, then send chunks as the requestor deletes the property.
		_ = b.c.ChangeWindowAttributes(w, x11.WindowAttributes{Mask: x11.CWEventMask, EventMask: x11.MaskPropertyChange})
		b.setCard32(w, prop, b.atom("INCR"), uint32(len(data)))
		c.incr[incrKey{w, prop}] = &incrOut{data: data, typ: typ}
		reply(prop)
		return
	}
	_ = b.c.ChangeProperty(x11.PropModeReplace, w, prop, typ, 8, data)
	reply(prop)
}

func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r < 256 {
			out = append(out, byte(r))
		} else {
			out = append(out, '?')
		}
	}
	return out
}

func (b *x11Backend) setPropAtoms(w x11.Window, prop, typ x11.Atom, atoms ...x11.Atom) {
	v := make([]uint32, len(atoms))
	for i, a := range atoms {
		v[i] = uint32(a)
	}
	b.setCard32(w, prop, typ, v...)
}

// onPropertyDeleted sends the next INCR chunk when the requestor deleted the property.
func (c *x11Clip) onPropertyNotify(e *x11.PropertyNotifyEvent) bool {
	b := c.b
	if e.Deleted {
		k := incrKey{e.Window, e.Atom}
		if o, ok := c.incr[k]; ok {
			limit := b.c.MaxRequestBytes() - 1024
			n := min(limit, len(o.data)-o.pos)
			_ = b.c.ChangeProperty(x11.PropModeReplace, e.Window, e.Atom, o.typ, 8, o.data[o.pos:o.pos+n])
			o.pos += n
			if n == 0 {
				delete(c.incr, k)
			}
			return true
		}
		return false
	}
	if in := c.in; in != nil && e.Window == b.helper && e.Atom == in.prop {
		c.readChunk()
		return true
	}
	return false
}

func (c *x11Clip) onNotify(e *x11.SelectionNotifyEvent) { c.notify = e }

// readChunk takes the next INCR chunk from our property.
func (c *x11Clip) readChunk() {
	in := c.in
	data, typ, ok := c.b.readProp(c.b.helper, in.prop, true)
	if !ok || typ == 0 {
		return
	}
	if len(data) == 0 {
		in.done = true
		return
	}
	if len(in.buf)+len(data) > maxClipData {
		in.fail, in.done = true, true
		return
	}
	in.buf = append(in.buf, data...)
}

// readProp reads a whole property, deleting it when asked; the size is bounded.
func (b *x11Backend) readProp(w x11.Window, prop x11.Atom, del bool) (data []byte, typ x11.Atom, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var off uint32
	for {
		p, err := b.c.GetProperty(ctx, w, prop, 0, off, 1<<18, false)
		if err != nil || p == nil {
			return nil, 0, false
		}
		typ = p.Type
		if len(data)+len(p.Value) > maxClipData+4 {
			return nil, typ, false
		}
		data = append(data, p.Value...)
		off += uint32(len(p.Value) / 4)
		if p.BytesAfter == 0 || len(p.Value) == 0 {
			break
		}
	}
	if del {
		_ = b.c.DeleteProperty(w, prop)
	}
	return data, typ, true
}

// convert asks the owner to convert the selection to target and returns the data.
func (c *x11Clip) convert(sel int, target x11.Atom) ([]byte, x11.Atom, bool) {
	return c.convertFrom(c.selAtom(sel), target, x11.CurrentTime)
}

// convertFrom is convert for any selection, such as a drag's.
func (c *x11Clip) convertFrom(selection, target x11.Atom, at x11.Timestamp) ([]byte, x11.Atom, bool) {
	b := c.b
	prop := b.atom("ONEPLATFORM_SELECTION")
	c.notify = nil
	_ = b.c.DeleteProperty(b.helper, prop)
	if err := b.c.ConvertSelection(b.helper, selection, target, prop, at); err != nil {
		return nil, 0, false
	}
	if !b.waitFor(3*time.Second, func() bool { return c.notify != nil }) {
		return nil, 0, false
	}
	n := c.notify
	if n.Property == 0 || n.Target != target {
		return nil, 0, false
	}
	data, typ, ok := b.readProp(b.helper, n.Property, false)
	if !ok {
		_ = b.c.DeleteProperty(b.helper, n.Property)
		return nil, 0, false
	}
	if typ != b.atom("INCR") {
		_ = b.c.DeleteProperty(b.helper, n.Property)
		return data, typ, true
	}
	// INCR: deleting the property asks the owner for the first chunk.
	c.in = &incrIn{prop: n.Property}
	_ = b.c.DeleteProperty(b.helper, n.Property)
	b.flush()
	ok = b.waitFor(10*time.Second, func() bool { return c.in.done })
	in := c.in
	c.in = nil
	if !ok || in.fail {
		return nil, 0, false
	}
	return in.buf, b.atom("UTF8_STRING"), true
}

func (c *x11Clip) GetText(sel int) (string, error) {
	if !c.Supports(sel) {
		return "", nil
	}
	if c.owned[sel] {
		return string(c.own[sel][backend.TextMIME]), nil
	}
	b := c.b
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if o, err := b.c.GetSelectionOwner(ctx, c.selAtom(sel)); err != nil || o == 0 {
		return "", nil
	}
	// Ask the owner what it offers first: some owners answer every target
	// with their one format, which must not be read as text.
	offered, known := c.targets(sel)
	for _, name := range []string{"UTF8_STRING", "text/plain;charset=utf-8", "STRING"} {
		if known && !offered[name] {
			continue
		}
		a := b.atom(name)
		if data, _, ok := c.convert(sel, a); ok {
			if i := strings.IndexByte(string(data), 0); i >= 0 {
				data = data[:i] // text ends at the first NUL
			}
			if name == "STRING" {
				r := make([]rune, len(data))
				for i, v := range data {
					r[i] = rune(v)
				}
				return string(r), nil
			}
			if !utf8.Valid(data) {
				return strings.ToValidUTF8(string(data), "\uFFFD"), nil
			}
			return string(data), nil
		}
	}
	return "", nil
}

// targets returns the owner's TARGETS as a set; known is false when the owner
// does not answer.
func (c *x11Clip) targets(sel int) (set map[string]bool, known bool) {
	list, _ := c.Offered(sel)
	if len(list) == 0 {
		return nil, false
	}
	set = map[string]bool{}
	for _, n := range list {
		set[n] = true
	}
	return set, true
}

func (c *x11Clip) Offered(sel int) ([]string, error) {
	b := c.b
	if !c.Supports(sel) {
		return nil, nil
	}
	if c.owned[sel] {
		var out []string
		for _, m := range slices.Sorted(maps.Keys(c.own[sel])) {
			out = append(out, m)
			if m == backend.TextMIME {
				out = append(out, "text/plain", "UTF8_STRING", "STRING")
			}
		}
		return out, nil
	}
	data, _, ok := c.convert(sel, b.atom("TARGETS"))
	if !ok {
		return nil, nil
	}
	var out []string
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, a := range decodeAtomList(data, b.c.Setup().ImageByteOrder == 1) {
		if n, err := b.c.GetAtomName(ctx, x11.Atom(a)); err == nil {
			out = append(out, n)
		}
	}
	return out, nil
}

// GetData returns the selection converted to the target named mime.
func (c *x11Clip) GetData(sel int, mime string) ([]byte, error) {
	if !c.Supports(sel) {
		return nil, nil
	}
	if c.owned[sel] {
		return bytes.Clone(c.own[sel][mime]), nil
	}
	if offered, known := c.targets(sel); !known || !offered[mime] {
		return nil, nil
	}
	data, _, ok := c.convert(sel, c.b.atom(mime))
	if !ok {
		return nil, nil
	}
	return data, nil
}

// maxOffered bounds how many targets of a selection owner are looked up.
const maxOffered = 256

// decodeAtomList reads the atoms of a TARGETS reply: 32-bit words in the
// server's byte order. A trailing partial word is ignored and at most
// maxOffered atoms are returned, whatever the owner sent.
func decodeAtomList(data []byte, bigEndian bool) []uint32 {
	n := min(len(data)/4, maxOffered)
	out := make([]uint32, 0, n)
	for i := 0; i < n; i++ {
		p := data[i*4:]
		if bigEndian {
			out = append(out, uint32(p[0])<<24|uint32(p[1])<<16|uint32(p[2])<<8|uint32(p[3]))
		} else {
			out = append(out, uint32(p[3])<<24|uint32(p[2])<<16|uint32(p[1])<<8|uint32(p[0]))
		}
	}
	return out
}
