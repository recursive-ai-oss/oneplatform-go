//go:build linux

package wl

import (
	"bytes"
	"testing"
)

// xdg-toplevel-icon-v1: an icon gets its name and buffers, then goes on the
// toplevel.
func TestSetIcon(t *testing.T) {
	s, d, ctx := testServer(t, &dragCompositor{icons: true})
	w, err := d.NewToplevel(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if w.SetIcon(nil, "") {
		t.Fatal("an empty icon was taken")
	}
	if !w.SetIcon([]Icon{{Width: 2, Height: 1, RGBA: make([]byte, 8)}}, "app") {
		t.Fatal("the icon was refused")
	}
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.expect(t, ctx, "icon name app", "icon buffer scale 1", "set_icon")
	w.Close()
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.expect(t, ctx, "icon destroyed")
}

func TestSetIconWithoutTheProtocol(t *testing.T) {
	_, _, w, _ := dragDisplay(t)
	if w.SetIcon(nil, "app") {
		t.Fatal("taken by a compositor without xdg-toplevel-icon")
	}
}

func TestIconPixels(t *testing.T) {
	dst := make([]byte, 16)
	squarePremultiplied(dst, 2, Icon{Width: 2, Height: 1, RGBA: []byte{255, 0, 0, 128, 0, 255, 0, 255}})
	want := []byte{0, 0, 128, 128, 0, 255, 0, 255, 0, 0, 0, 0, 0, 0, 0, 0}
	if !bytes.Equal(dst, want) {
		t.Fatalf("%v", dst)
	}
}
