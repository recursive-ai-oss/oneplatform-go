package appearance

import (
	"image/color"
	"testing"
)

type fakePage struct {
	on     map[string]bool
	font   float64
	colors map[string]string
}

func (f fakePage) matches(q string) bool          { return f.on[q] }
func (f fakePage) rootFontSize() float64          { return f.font }
func (f fakePage) systemColor(name string) string { return f.colors[name] }

func TestPageSettings(t *testing.T) {
	plain := pageSettings(fakePage{on: map[string]bool{queryLight: true, queryFine: true, queryAnyFine: true}, font: 16})
	if want := (Settings{Scheme: SchemeLight, HasMouse: true, TextScale: 1}); plain != want {
		t.Errorf("a plain desktop page: %+v", plain)
	}
	phone := pageSettings(fakePage{on: map[string]bool{queryDark: true, queryStill: true, queryCoarse: true, queryAnyCoarse: true,
		queryForced: true}, font: 24, colors: map[string]string{"Canvas": "rgb(0, 0, 0)", "CanvasText": "rgb(255, 255, 0)",
		"AccentColor": "rgb(1, 2, 3)", "LinkText": "rgb(999, 0, 0)"}})
	want := Settings{Scheme: SchemeDark, ReducedMotion: true, PrimaryPointer: PointerCoarse, HasTouch: true, TextScale: 1.5,
		Accent: color.RGBA{1, 2, 3, 255}, HasAccent: true,
		Palette: ForcedPalette{Canvas: color.RGBA{0, 0, 0, 255}, CanvasText: color.RGBA{255, 255, 0, 255}}}
	if phone != want {
		t.Errorf("a forced-colors phone page: %+v", phone)
	}
}
