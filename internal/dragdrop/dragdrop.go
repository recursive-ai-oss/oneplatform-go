// Package dragdrop is the part of a received drag every window system shares:
// the offer a program answers and reads, and the parsing of what it reads.
package dragdrop

import (
	"net/url"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/oneplatform/event"
)

// Bounds on what a drag source may hand over.
const (
	MaxData    = event.MaxDragData
	MaxFormats = 256
	maxURIs    = event.MaxDragURIs
)

// URIList is the MIME type of a list of addresses (RFC 2483), HTML that of an
// HTML fragment.
const (
	URIList = event.MIMEURIList
	HTML    = event.MIMEHTML
)

// TextFormats are the plain-text types, most exact first. The last is
// Latin-1.
var TextFormats = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING"}

// Source is what a window system does for one drag.
type Source interface {
	// Answer tells the source what a drop would do.
	Answer(event.DragAction)
	// Read fetches one of the offered formats.
	Read(mime string) ([]byte, error)
	// Finish ends a drag, dropped or not.
	Finish(event.DragAction)
}

// Offer is one drag over one window. It belongs to the app's goroutine.
type Offer struct {
	src             Source
	formats         []string
	allowed, answer event.DragAction
	dropped, ended  bool
}

// New returns the offer of a drag.
func New(src Source, formats []string, allowed event.DragAction) *Offer {
	return &Offer{src: src, formats: slices.Clone(formats[:min(len(formats), MaxFormats)]), allowed: allowed}
}

// Formats implements [event.DragOffer].
func (o *Offer) Formats() []string { return slices.Clone(o.formats) }

// Allowed implements [event.DragOffer].
func (o *Offer) Allowed() event.DragAction { return o.allowed }

// SetAllowed follows a source that changes what it permits during a drag.
func (o *Offer) SetAllowed(a event.DragAction) { o.allowed = a }

// Accept implements [event.DragOffer].
func (o *Offer) Accept(a event.DragAction) {
	if a&o.allowed != a || a&(a-1) != 0 {
		a = event.DragNone
	}
	if o.ended || o.dropped || a == o.answer {
		return
	}
	o.answer = a
	o.src.Answer(a)
}

// Accepted implements [event.DragOffer].
func (o *Offer) Accepted() event.DragAction { return o.answer }

// Dropped implements [event.DragOffer].
func (o *Offer) Dropped() bool { return o.dropped }

// Drop marks the offer as dropped.
func (o *Offer) Drop() { o.dropped = true }

// HasFiles implements [event.DragOffer].
func (o *Offer) HasFiles() bool { return slices.Contains(o.formats, URIList) }

// HasText implements [event.DragOffer].
func (o *Offer) HasText() bool { return o.textFormat() != "" }

func (o *Offer) textFormat() string {
	for _, f := range TextFormats {
		if slices.Contains(o.formats, f) {
			return f
		}
	}
	return ""
}

// Data implements [event.DragOffer].
func (o *Offer) Data(mime string) ([]byte, error) {
	if o.ended || !slices.Contains(o.formats, mime) {
		return nil, event.ErrDragData
	}
	b, err := o.src.Read(mime)
	if err == nil && len(b) > MaxData {
		return nil, event.ErrDragData
	}
	return b, err
}

// Files implements [event.DragOffer].
func (o *Offer) Files() ([]string, error) {
	files, _, err := o.list()
	return files, err
}

// URLs implements [event.DragOffer].
func (o *Offer) URLs() ([]string, error) {
	_, urls, err := o.list()
	return urls, err
}

func (o *Offer) list() (files, urls []string, err error) {
	b, err := o.Data(URIList)
	if err != nil {
		return nil, nil, err
	}
	files, urls = ParseURIList(b)
	return files, urls, nil
}

// Text implements [event.DragOffer].
func (o *Offer) Text() (string, error) {
	f := o.textFormat()
	b, err := o.Data(f)
	if err != nil {
		return "", err
	}
	if f == "STRING" {
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r), nil
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError)), nil
}

// HasHTML implements [event.DragOffer].
func (o *Offer) HasHTML() bool { return slices.Contains(o.formats, HTML) }

// HTML implements [event.DragOffer].
func (o *Offer) HTML() (string, error) {
	b, err := o.Data(HTML)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(b), string(utf8.RuneError)), nil
}

// Finish implements [event.DragOffer].
func (o *Offer) Finish(a event.DragAction) {
	if o.ended {
		return
	}
	o.ended = true
	if !o.dropped || a&o.allowed != a {
		a = event.DragNone
	}
	o.src.Finish(a)
}

// End closes an offer that left or was replaced, without telling the source.
func (o *Offer) End() { o.ended = true }

// ParseURIList splits a text/uri-list into the local paths of its file: URIs
// and its other addresses. Comments and malformed lines are skipped.
func ParseURIList(b []byte) (files, urls []string) {
	return parseURIList(b, runtime.GOOS == "windows")
}

func parseURIList(b []byte, windows bool) (files, urls []string) {
	s := string(b)
	for s != "" && len(files)+len(urls) < maxURIs {
		var line string
		line, s, _ = strings.Cut(s, "\n")
		line = strings.Trim(line, " \r\x00")
		if line == "" || line[0] == '#' || !utf8.ValidString(line) {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme == "" {
			continue
		}
		if u.Scheme != "file" {
			urls = append(urls, line)
			continue
		}
		if p, ok := localPath(u, windows); ok {
			files = append(files, p)
		}
	}
	return files, urls
}

// localPath is the path a file: URI names here. Windows writes a drive path
// with backslashes and reaches a file of another host through its UNC name;
// elsewhere such a file has no path.
func localPath(u *url.URL, windows bool) (string, bool) {
	p := u.Path
	if !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return "", false
	}
	if u.Host != "" && u.Host != "localhost" {
		if !windows {
			return "", false
		}
		p = "//" + u.Host + p
	}
	if !windows {
		return p, true
	}
	if len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return strings.ReplaceAll(p, "/", `\`), true
}

// Dropped is the action to give a source on a system that takes the answer
// from the drop itself. answered is what the source was last told while the
// drag was over the window; did is what the program passed to Finish, when
// finished says it has. A source told of a move deletes its original, so a
// move is only given where the program says it moved.
func Dropped(answered, did event.DragAction, finished bool) event.DragAction {
	switch {
	case !finished && answered == event.DragMove:
		return event.DragNone
	case !finished, did == event.DragMove && answered != event.DragMove:
		return answered
	}
	return did
}
