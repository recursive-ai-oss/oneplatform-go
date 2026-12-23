// Package appearance reads the desktop's appearance preferences — colour
// scheme, contrast, reduced motion, accent colour and text scale — and reports
// their changes.
//
// On Linux they come from the XDG desktop portal's Settings interface on the
// session bus, on macOS from AppKit (see [Watch] for its threading), on
// Windows from the user's settings and in a browser from CSS media queries.
// Other systems answer [ErrUnsupported].
//
// A program with windows uses App.Appearance of package oneplatform, which
// works on every system, and event.AppearanceChanged. This package is for a
// program without an App.
package appearance

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"image/color"
	"math"
	"strconv"
)

// ErrUnsupported is returned (wrapped) where the preferences cannot be read:
// a system without a reader, or a session with no settings portal.
var ErrUnsupported = errs.Unsupported("appearance: the desktop's preferences cannot be read here")

// Scheme is the preferred colour scheme.
type Scheme uint8

// The colour schemes. The zero value is no stated preference, which pages
// treat as light.
const (
	SchemeNoPreference Scheme = iota
	SchemeDark
	SchemeLight
)

// Settings are the preferences as last read. The zero value is a desktop with
// no preferences: light, normal contrast, motion, no accent, text scale 1.
type Settings struct {
	// Scheme is the preferred colour scheme.
	Scheme Scheme
	// HighContrast says the person asked for higher contrast.
	HighContrast bool
	// LessContrast says the person asked for less contrast.
	LessContrast bool
	// ReducedTransparency says the person asked for less transparency.
	ReducedTransparency bool
	// Palette is a forced-colors theme's system colours; the zero value means
	// colours are not forced.
	Palette ForcedPalette
	// PrimaryPointer is the main pointing device; the zero value is a mouse.
	PrimaryPointer Pointer
	// HasTouch and HasMouse say which devices are attached besides the primary.
	HasTouch, HasMouse bool
	// ReducedMotion says the person asked for less motion.
	ReducedMotion bool
	// Accent is the accent colour; meaningful only when HasAccent is true.
	Accent    color.RGBA
	HasAccent bool
	// TextScale is the factor the desktop enlarges text by; 0 means unset and
	// counts as 1.
	TextScale float64
}

// The namespaces of the Settings portal that carry preferences: the portal's
// own, and the GNOME interface schema desktop backends pass through.
const (
	nsFreedesktop = "org.freedesktop.appearance"
	nsGNOME       = "org.gnome.desktop.interface"
	nsKDE         = "org.kde.kdeglobals.KDE"
	nsKDEGeneral  = "org.kde.kdeglobals.General"
)

// state holds the raw values by source so that a change to one key never
// loses what another key says.
type state struct {
	scheme                           Scheme
	contrast                         bool
	lowContrast, opaque, noKDEMotion bool
	kdeScale                         float64
	motion                           bool // reduced-motion of the portal
	animations                       *bool
	accent                           color.RGBA
	hasAccent                        bool
	textScale                        float64
}

func (s state) settings() Settings {
	scale := s.textScale
	if scale == 0 {
		scale = s.kdeScale
	}
	return Settings{
		Scheme: s.scheme, HighContrast: s.contrast, LessContrast: s.lowContrast, ReducedTransparency: s.opaque,
		ReducedMotion: s.motion || s.noKDEMotion || (s.animations != nil && !*s.animations),
		Accent:        s.accent, HasAccent: s.hasAccent, TextScale: scale,
	}
}

// set applies one setting. Unknown keys and values of the wrong type or out of
// range are ignored or reset to "no preference", as the Settings portal
// specification asks.
func (s *state) set(ns, key string, v any) {
	switch {
	case ns == nsFreedesktop && key == "color-scheme":
		switch n, _ := v.(uint32); n {
		case 1:
			s.scheme = SchemeDark
		case 2:
			s.scheme = SchemeLight
		default:
			s.scheme = SchemeNoPreference
		}
	case ns == nsFreedesktop && key == "contrast":
		n, _ := v.(uint32)
		s.contrast, s.lowContrast = n == 1, false
	case ns == nsFreedesktop && key == "reduced-transparency":
		n, _ := v.(uint32)
		s.opaque = n == 1
	case ns == nsKDE && key == "AnimationDurationFactor":
		s.noKDEMotion = kdeNumber(v) == 0
	case ns == nsKDEGeneral && key == "forceFontDPI":
		// The text size as dots per inch over 96, within the range of the GNOME key.
		if f := kdeNumber(v) / 96; f >= 0.5 && f <= 3 {
			s.kdeScale = f
		} else {
			s.kdeScale = 0
		}
	case ns == nsFreedesktop && key == "reduced-motion":
		n, _ := v.(uint32)
		s.motion = n == 1
	case ns == nsFreedesktop && key == "accent-color":
		s.accent, s.hasAccent = accent(v)
	case ns == nsGNOME && key == "enable-animations":
		if b, ok := v.(bool); ok {
			s.animations = &b
		}
	case ns == nsGNOME && key == "text-scaling-factor":
		// The schema's own range.
		if f, ok := v.(float64); ok && f >= 0.5 && f <= 3 {
			s.textScale = f
		} else {
			s.textScale = 0
		}
	}
}

// accent decodes the (ddd) sRGB triple; values outside [0, 1] mean no accent.
func accent(v any) (color.RGBA, bool) {
	var c [3]float64
	a, ok := v.([]any)
	if !ok || len(a) != 3 {
		return color.RGBA{}, false
	}
	for i, x := range a {
		f, ok := x.(float64)
		if !ok || math.IsNaN(f) || f < 0 || f > 1 {
			return color.RGBA{}, false
		}
		c[i] = f
	}
	b := func(f float64) uint8 { return uint8(math.Round(f * 255)) }
	return color.RGBA{b(c[0]), b(c[1]), b(c[2]), 255}, true
}

// ForcedPalette holds a forced-colors theme's system colours, named as CSS
// names them.
type ForcedPalette struct {
	// The colours of the CSS system colour keywords of the same names.
	Canvas, CanvasText, LinkText, GrayText, Highlight, HighlightText, ButtonFace, ButtonText color.RGBA
}

// ForcedColors reports whether the desktop forces a palette.
func (s Settings) ForcedColors() bool { return s.Palette != (ForcedPalette{}) }

// Pointer is how precise a pointing device is, as the CSS pointer feature.
type Pointer uint8

const (
	// PointerFine is a mouse, touchpad or pen.
	PointerFine Pointer = iota
	// PointerCoarse is a finger.
	PointerCoarse
	// PointerNone is no pointing device.
	PointerNone
)

// AnyPointer is the finest device attached, as the CSS any-pointer feature
// combines them.
func (s Settings) AnyPointer() Pointer {
	switch {
	case s.HasMouse:
		return PointerFine
	case s.PrimaryPointer == PointerNone && s.HasTouch:
		return PointerCoarse
	}
	return s.PrimaryPointer
}

// Hover reports whether the primary pointer can hover.
func (s Settings) Hover() bool { return s.PrimaryPointer == PointerFine }

// AnyHover reports whether any attached device can hover.
func (s Settings) AnyHover() bool { return s.Hover() || s.HasMouse }

// kdeNumber reads a kdeglobals value, which the portal passes as text; -1 for
// anything else.
func kdeNumber(v any) float64 {
	if t, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(f) {
			return f
		}
	}
	return -1
}

// withPointers fills in the pointing devices attached: a mouse or touchpad and
// a touch screen. With neither found the desktop's default, a mouse, stands.
func (s Settings) withPointers(mouse, touch bool) Settings {
	s.HasMouse, s.HasTouch = mouse || !touch, touch
	if !s.HasMouse {
		s.PrimaryPointer = PointerCoarse
	}
	return s
}
