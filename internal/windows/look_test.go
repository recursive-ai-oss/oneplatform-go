package windows

import (
	"image/color"
	"testing"

	"recursiveai.org/go/oneplatform/appearance"
)

func TestLookSettings(t *testing.T) {
	none := look{lightTheme: -1, transparency: -1, textScale: -1, colorization: -1, mouse: true}
	if got, want := none.settings(), (appearance.Settings{HasMouse: true}); got != want {
		t.Errorf("nothing read: %+v, want %+v", got, want)
	}
	dark := look{lightTheme: 0, transparency: 0, textScale: 150, animationsOff: true, colorization: 0xc4_10_20_30, touch: true}
	want := appearance.Settings{Scheme: appearance.SchemeDark, ReducedTransparency: true, ReducedMotion: true, TextScale: 1.5,
		Accent: color.RGBA{0x10, 0x20, 0x30, 255}, HasAccent: true, HasTouch: true, PrimaryPointer: appearance.PointerCoarse}
	if got := dark.settings(); got != want {
		t.Errorf("dark: %+v, want %+v", got, want)
	}
	// GetSysColor puts red in the low byte.
	high := look{lightTheme: 1, transparency: 1, textScale: 9999, colorization: -1, highContrast: true}
	high.sys = [8]uint32{0x000000, 0x00ffff, 1, 2, 3, 4, 5, 0x0000ff}
	got := high.settings()
	if !got.HighContrast || !got.ForcedColors() || got.Scheme != appearance.SchemeLight || got.TextScale != 0 ||
		got.Palette.CanvasText != (color.RGBA{255, 255, 0, 255}) || got.Palette.ButtonText != (color.RGBA{255, 0, 0, 255}) ||
		got.PrimaryPointer != appearance.PointerNone {
		t.Errorf("high contrast: %+v", got)
	}
}
