//go:build linux

package wl

import (
	"fmt"
	"testing"
)

// xdg-activation-v1: the surface of a token request is the one asking, which
// has the input, not the one to be activated.
func TestActivateAsksForTheWindowWithTheInput(t *testing.T) {
	s, d, _, ctx := dragDisplay(t)
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	surface := s.surface
	s.mu.Unlock()
	second, err := d.NewToplevel(Config{AppID: "org.example.app"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	pointer := s.pointer
	s.mu.Unlock()
	s.event(pointer, 0, word(nil, 5, surface, 256, 256)) // wl_pointer.enter on the first window
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	if err := second.ActivateWith(""); err != nil {
		t.Fatal(err)
	}
	if err := d.Roundtrip(ctx); err != nil {
		t.Fatal(err)
	}
	s.expect(t, ctx, "token app org.example.app", fmt.Sprintf("token surface %d", surface))
}
