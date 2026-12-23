//go:build darwin && !ios && (amd64 || arm64)

package darwin

import (
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/dragdrop"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

const testDragBoard = "org.recursiveai.oneplatform.test.drag"

// The destination methods are sent what AppKit would send them, with a named
// pasteboard standing for the drag's. No input is posted.
func TestDragDestination(t *testing.T) {
	desktop(t)
	onMain(func() {
		b, r := start(t)
		defer b.Close()
		bw, err := b.NewWindow(backend.WindowSpec{ID: 1, Title: "drop", Width: 300, Height: 200})
		if err != nil {
			t.Fatal(err)
		}
		w := bw.(*win)
		if err := w.SetAcceptDrops(true); err != nil {
			t.Fatal(err)
		}
		var pb ns.ID
		ns.Pool(func() {
			pb = ns.Retain(ns.Send(ns.Class("NSPasteboard"), "pasteboardWithName:", ns.String(testDragBoard)))
			ns.Send(pb, "clearContents")
			items := dragItems(map[string][]byte{backend.TextMIME: []byte("dragged"), dragdrop.URIList: []byte("file:///tmp/a%20b\r\nhttps://example.org/\r\n")})
			if !ns.Bool(pb, "writeObjects:", ns.Array(items...)) {
				t.Error("the pasteboard refused the items")
			}
		})
		defer ns.Release(pb)
		_, err = ns.NewClass("OnePlatformTestDrag", "NSObject", nil, []ns.Method{
			{Sel: "draggingPasteboard", Types: "@@:", Do: func(c *ns.Call) { c.Return(pb) }},
			{Sel: "draggingLocation", Types: "{CGPoint=dd}@:", Do: func(c *ns.Call) { c.ReturnPoint(ns.Point{X: 30, Y: 150}) }},
			{Sel: "draggingSourceOperationMask", Types: "Q@:", Do: func(c *ns.Call) { c.Return(opCopy | opMove) }},
		})
		if err != nil {
			t.Fatal(err)
		}
		info := ns.New("OnePlatformTestDrag")
		defer ns.Release(info)
		if op := ns.Send(w.view, "draggingEntered:", info); op != opNone {
			t.Fatal("accepted before the program answered", op)
		}
		pump(t, b, 100*time.Millisecond)
		var enter event.DragEnter
		for _, e := range r.events {
			if e, ok := e.(event.DragEnter); ok {
				enter = e
			}
		}
		if enter.Offer == nil || enter.X != 30 || !enter.Offer.HasFiles() || !enter.Offer.HasText() || enter.Offer.Allowed() != event.DragCopy|event.DragMove {
			t.Fatalf("%+v", enter)
		}
		enter.Offer.Accept(event.DragMove)
		if op := ns.Send(w.view, "draggingUpdated:", info); op != opMove {
			t.Fatal("answer", op)
		}
		if ns.Send(w.view, "performDragOperation:", info)&0xff == 0 {
			t.Fatal("drop refused")
		}
		if s, err := enter.Offer.Text(); err != nil || s != "dragged" {
			t.Errorf("text %q %v", s, err)
		}
		if f, err := enter.Offer.Files(); err != nil || len(f) != 1 || f[0] != "/tmp/a b" {
			t.Errorf("files %q %v", f, err)
		}
		if u, err := enter.Offer.URLs(); err != nil || len(u) != 1 || u[0] != "https://example.org/" {
			t.Errorf("urls %q %v", u, err)
		}
	})
}
