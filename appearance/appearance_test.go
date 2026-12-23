package appearance

import (
	"image/color"
	"testing"
)

func TestStateSet(t *testing.T) {
	var s state
	s.set(nsFreedesktop, "color-scheme", uint32(1))
	s.set(nsFreedesktop, "accent-color", []any{1.0, 0.5, 0.0})
	s.set(nsGNOME, "enable-animations", false)
	s.set(nsGNOME, "text-scaling-factor", 1.5)
	want := Settings{Scheme: SchemeDark, ReducedMotion: true, Accent: color.RGBA{255, 128, 0, 255}, HasAccent: true, TextScale: 1.5}
	if got := s.settings(); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// Out of range and mistyped values mean no preference.
	s.set(nsFreedesktop, "color-scheme", uint32(7))
	s.set(nsFreedesktop, "accent-color", []any{-1.0, 0.0, 0.0})
	s.set(nsGNOME, "enable-animations", true)
	s.set(nsGNOME, "text-scaling-factor", 100.0)
	if got := s.settings(); got != (Settings{}) {
		t.Fatalf("got %+v, want none", got)
	}
}
