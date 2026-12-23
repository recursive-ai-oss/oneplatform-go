//go:build linux

package oneplatform_test

import (
	"context"
	"encoding/binary"
	"os"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// A second X client plays the drag source of XDND version 5.
func TestX11TakesADrag(t *testing.T) {
	app := x11App(t)
	w, err := app.NewWindow(oneplatform.WithSize(200, 100))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetAcceptDrops(true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	{
		wctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		_ = app.Wait(wctx)
		cancel()
	}

	c, err := x11.Dial(ctx, os.Getenv("DISPLAY"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	atom := func(n string) x11.Atom {
		a, err := c.InternAtom(ctx, n, false)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	root := c.Screen(0).Root
	source, err := c.NewID()
	if err != nil {
		t.Fatal(err)
	}
	sw := x11.Window(source)
	if err := c.CreateWindow(sw, x11.CreateWindowParams{Parent: root, Width: 1, Height: 1}); err != nil {
		t.Fatal(err)
	}
	uriList, text := atom("text/uri-list"), atom("text/plain;charset=utf-8")
	data := map[x11.Atom]string{uriList: "file:///tmp/a%20file\r\n", text: "dragged"}
	c.SetSelectionOwner(sw, atom("XdndSelection"), x11.CurrentTime)
	target := x11.Window(w.NativeHandle().Window)
	_, rx, ry, _, err := c.TranslateCoordinates(ctx, target, root, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	status, finished := atom("XdndStatus"), atom("XdndFinished")
	notify := c.Setup().ImageByteOrder
	var order binary.ByteOrder = binary.LittleEndian
	if notify == 1 {
		order = binary.BigEndian
	}
	replies := make(chan [5]uint32, 64)
	done := make(chan [5]uint32, 4)
	go func() {
		for {
			ev, err := c.Next(ctx)
			if err != nil {
				return
			}
			switch e := ev.(type) {
			case *x11.ClientMessageEvent:
				switch e.Type {
				case status:
					replies <- e.Words32()
				case finished:
					done <- e.Words32()
				}
			case *x11.SelectionRequestEvent:
				c.ChangeProperty(0, e.Requestor, e.Property, e.Target, 8, []byte(data[e.Target]))
				var n [32]byte
				n[0] = 31 // SelectionNotify
				for i, v := range []uint32{uint32(e.Time), uint32(e.Requestor), uint32(e.Selection), uint32(e.Target), uint32(e.Property)} {
					order.PutUint32(n[4+4*i:], v)
				}
				c.SendEvent(false, e.Requestor, 0, n[:])
			}
		}
	}()
	send := func(message string, d ...uint32) {
		if err := c.SendClientMessage(target, 0, target, atom(message), append([]uint32{uint32(sw)}, d...)...); err != nil {
			t.Fatal(err)
		}
	}
	next := func() event.Event {
		for ctx.Err() == nil {
			if ev, ok := app.Next(); ok {
				switch ev.(type) {
				case event.DragEnter, event.DragOver, event.DragLeave, event.Drop:
					return ev
				}
				continue
			}
			{
				wctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				_ = app.Wait(wctx)
				cancel()
			}
		}
		t.Fatal("no drag event")
		return nil
	}
	reply := func(ch chan [5]uint32) [5]uint32 {
		select {
		case d := <-ch:
			return d
		case <-ctx.Done():
			t.Fatal("no reply to the source")
			return [5]uint32{}
		}
	}
	at := uint32(rx+10)<<16 | uint32(uint16(ry+20))
	move := uint32(atom("XdndActionMove"))

	send("XdndEnter", 5<<24, uint32(uriList), uint32(text), 0)
	send("XdndPosition", 0, at, 0, move)
	enter, ok := next().(event.DragEnter)
	if !ok || enter.Offer.Allowed() != event.DragMove || !enter.Offer.HasFiles() || !enter.Offer.HasText() {
		t.Fatalf("enter %+v", enter)
	}
	if d := reply(replies); d[1]&1 != 0 {
		t.Fatal("accepted before the program answered", d)
	}
	enter.Offer.Accept(event.DragMove)
	if d := reply(replies); d[1]&1 != 1 || d[4] != move {
		t.Fatal("status after accept", d)
	}
	send("XdndDrop", 0, uint32(x11.CurrentTime), 0, 0)
	drop, ok := next().(event.Drop)
	if !ok {
		t.Fatalf("%+v", drop)
	}
	if s, err := drop.Offer.Text(); err != nil || s != "dragged" {
		t.Fatalf("text %q %v", s, err)
	}
	if f, err := drop.Offer.Files(); err != nil || !slices.Equal(f, []string{"/tmp/a file"}) {
		t.Fatalf("files %q %v", f, err)
	}
	drop.Offer.Finish(event.DragMove)
	if d := reply(done); d[1]&1 != 1 || d[2] != move {
		t.Fatal("finished", d)
	}
}
