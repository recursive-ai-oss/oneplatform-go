//go:build windows

package windows

import (
	"bytes"
	"image"
	"image/png"
	"runtime"
	"slices"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/internal/backend"
	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// This test takes the machine's clipboard.
func TestClipboardFormats(t *testing.T) {
	r := newRig(t)
	c := r.b.(*be).clip
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{
		backend.TextMIME:    []byte("héllo"),
		"text/html":         []byte("<b>héllo €</b>"),
		"text/uri-list":     []byte("file:///C:/a%20b.txt\r\n"),
		"image/png":         pic.Bytes(),
		"application/x-own": {0xde, 0xad, 0, 1, 0},
	}
	if !c.SetData(0, want) {
		t.Fatal("SetData")
	}
	for m, b := range want {
		if got, err := c.GetData(0, m); err != nil || !bytes.Equal(got, b) {
			t.Errorf("%s: %q %v, want %q", m, got, err, b)
		}
	}
	offered, _ := c.Offered(0)
	for m := range want {
		if !slices.Contains(offered, m) {
			t.Errorf("%s is not offered: %q", m, offered)
		}
	}
	// The bitmap alone, as a program that knows only bitmaps leaves it.
	var dib []byte
	c.with(func() { dib = w32.ClipboardBytes(cfDIB) })
	if len(dib) == 0 {
		t.Fatal("no CF_DIB beside the PNG")
	}
	if !c.with(func() {
		w32.EmptyClipboard()
		w32.SetClipboardBytes(cfDIB, dib)
	}) {
		t.Fatal("not opened")
	}
	got, err := c.GetData(0, "image/png")
	if cfg, e := png.DecodeConfig(bytes.NewReader(got)); err != nil || e != nil || cfg.Width != 3 || cfg.Height != 2 {
		t.Errorf("from CF_DIB: %d bytes, %v %v", len(got), err, e)
	}
	if c.SetData(0, map[string][]byte{"application/x-own": nil}) {
		t.Error("an empty block was taken")
	}

	// Another thread holds the clipboard for a while.
	held := make(chan bool)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		ok := w32.OpenClipboard(0)
		held <- ok
		if ok {
			time.Sleep(300 * time.Millisecond)
			w32.CloseClipboard()
		}
	}()
	if !<-held {
		t.Fatal("the other thread did not get the clipboard")
	}
	if !c.SetText(0, "after") {
		t.Error("SetText gave up while another held the clipboard")
	}
}
