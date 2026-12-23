package windows

import (
	"image/color"

	"recursiveai.org/go/oneplatform/appearance"
)

// look is what the system says about how the user set it up, as read. A value
// the system did not give is -1.
type look struct {
	// The per-user registry values AppsUseLightTheme, EnableTransparency and
	// TextScaleFactor (a percentage, 100 to 225 in Settings).
	lightTheme, transparency, textScale int64
	// animationsOff is SPI_GETCLIENTAREAANIMATION answering false.
	animationsOff bool
	highContrast  bool
	// sys holds GetSysColor values, 0x00BBGGRR, in the order of
	// appearance.ForcedPalette; read only with high contrast.
	sys [8]uint32
	// colorization is DwmGetColorizationColor's 0xAARRGGBB.
	colorization int64
	mouse, touch bool
}

// settings turns the readings into the portable form.
func (l look) settings() appearance.Settings {
	s := appearance.Settings{ReducedMotion: l.animationsOff, ReducedTransparency: l.transparency == 0,
		HasMouse: l.mouse, HasTouch: l.touch}
	switch {
	case l.lightTheme == 0:
		s.Scheme = appearance.SchemeDark
	case l.lightTheme > 0:
		s.Scheme = appearance.SchemeLight
	}
	if l.textScale >= 50 && l.textScale <= 400 {
		s.TextScale = float64(l.textScale) / 100
	}
	if l.colorization >= 0 {
		c := uint32(l.colorization)
		s.Accent, s.HasAccent = color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 255}, true
	}
	if l.highContrast {
		rgb := func(v uint32) color.RGBA { return color.RGBA{uint8(v), uint8(v >> 8), uint8(v >> 16), 255} }
		s.HighContrast = true
		s.Palette = appearance.ForcedPalette{Canvas: rgb(l.sys[0]), CanvasText: rgb(l.sys[1]), LinkText: rgb(l.sys[2]),
			GrayText: rgb(l.sys[3]), Highlight: rgb(l.sys[4]), HighlightText: rgb(l.sys[5]),
			ButtonFace: rgb(l.sys[6]), ButtonText: rgb(l.sys[7])}
	}
	switch {
	case l.mouse:
		s.PrimaryPointer = appearance.PointerFine
	case l.touch:
		s.PrimaryPointer = appearance.PointerCoarse
	default:
		s.PrimaryPointer = appearance.PointerNone
	}
	return s
}
