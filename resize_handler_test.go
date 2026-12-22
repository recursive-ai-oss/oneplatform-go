package oneplatform_test

import (
	"context"
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func TestHeadlessResizeHandlerAndClipboard(t *testing.T) {
	a, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	if !a.Clipboard().SetText("copied", oneplatform.SelectionClipboard) {
		t.Fatal("set refused")
	}
	if got, err := a.Clipboard().Text(oneplatform.SelectionClipboard); got != "copied" || err != nil {
		t.Errorf("text %q, %v", got, err)
	}

	w, err := a.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	var sizes [][2]int
	w.SetResizeHandler(func(e event.Resize) { sizes = append(sizes, [2]int{e.Width, e.Height}) })
	w.RequestSize(321, 234)
	if err := a.Pump(context.Background(), -1); err != nil {
		t.Fatal(err)
	}
	queued := 0
	for ev, ok := a.Next(); ok; ev, ok = a.Next() {
		if r, is := ev.(event.Resize); is && r.Width == 321 && r.Height == 234 {
			queued++
		}
	}
	if len(sizes) != 1 || sizes[0] != [2]int{321, 234} || queued != 1 {
		t.Errorf("handler saw %v, %d events queued", sizes, queued)
	}
	w.SetResizeHandler(nil)
	w.RequestSize(300, 200)
	a.Pump(context.Background(), -1)
	if len(sizes) != 1 {
		t.Errorf("a removed handler ran: %v", sizes)
	}
}
