package dragdrop

import (
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/event"
)

func TestParseURIList(t *testing.T) {
	files, urls := parseURIList([]byte("# comment\r\nfile:///tmp/a%20b\r\nfile://localhost/x\r\nfile://elsewhere/y\r\nhttps://example.org/\r\nnot a uri\r\nfile:///bad%00\r\n"), false)
	if !slices.Equal(files, []string{"/tmp/a b", "/x"}) || !slices.Equal(urls, []string{"https://example.org/"}) {
		t.Fatalf("files %q urls %q", files, urls)
	}
	files, _ = ParseURIList([]byte(strings.Repeat("file:///a\n", maxURIs+10)))
	if len(files) != maxURIs {
		t.Fatalf("%d entries", len(files))
	}
}

type fake struct {
	answers  []event.DragAction
	finished []event.DragAction
}

func (f *fake) Answer(a event.DragAction)   { f.answers = append(f.answers, a) }
func (f *fake) Read(string) ([]byte, error) { return []byte("caf\xe9"), nil }
func (f *fake) Finish(a event.DragAction)   { f.finished = append(f.finished, a) }

func TestOffer(t *testing.T) {
	f := &fake{}
	o := New(f, []string{"STRING"}, event.DragCopy)
	o.Accept(event.DragMove) // not permitted: stays refused
	o.Accept(event.DragCopy)
	o.Accept(event.DragCopy)
	if s, err := o.Text(); err != nil || s != "caf\u00e9" {
		t.Fatal(s, err)
	}
	if _, err := o.Files(); err != event.ErrDragData {
		t.Fatal(err)
	}
	o.Drop()
	o.Finish(event.DragCopy)
	o.Finish(event.DragCopy)
	if !slices.Equal(f.answers, []event.DragAction{event.DragCopy}) || !slices.Equal(f.finished, []event.DragAction{event.DragCopy}) {
		t.Fatal(f.answers, f.finished)
	}
	if _, err := o.Text(); err != event.ErrDragData {
		t.Fatal("read after finish", err)
	}
}

func FuzzParseURIList(f *testing.F) {
	f.Add([]byte("file:///a\r\nhttp://b/\r\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		files, urls := parseURIList(b, false)
		// The Windows forms must not panic or go over the limit either.
		if w, _ := parseURIList(b, true); len(w) > maxURIs {
			t.Fatal("too many")
		}
		if len(files)+len(urls) > maxURIs {
			t.Fatal("too many")
		}
		for _, p := range files {
			if !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
				t.Fatalf("path %q", p)
			}
		}
	})
}

// A source told of a move deletes its original: only the program's word that
// it moved gives that answer.
func TestDropped(t *testing.T) {
	const n, c, m = event.DragNone, event.DragCopy, event.DragMove
	for _, x := range []struct {
		answered, did event.DragAction
		finished      bool
		want          event.DragAction
	}{
		{m, m, true, m},
		{m, n, true, n},
		{m, c, true, c},
		{m, n, false, n},
		{c, c, true, c},
		{c, m, true, c},
		{c, n, true, n},
		{c, n, false, c},
	} {
		if got := Dropped(x.answered, x.did, x.finished); got != x.want {
			t.Errorf("answered %v, did %v, finished %v: %v, want %v", x.answered, x.did, x.finished, got, x.want)
		}
	}
}
