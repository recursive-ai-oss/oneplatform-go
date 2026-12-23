package appearance

import (
	"image/color"
	"strconv"
	"strings"
)

// page is what a web page tells about the user's preferences.
type page interface {
	// matches evaluates a media query.
	matches(query string) bool
	// rootFontSize is the root element's font size in CSS pixels.
	rootFontSize() float64
	// systemColor is the computed value of a CSS system colour, "" where the
	// browser does not know the name.
	systemColor(name string) string
}

// The queries whose answers make up Settings
// (https://drafts.csswg.org/mediaqueries-5/).
const (
	queryDark         = "(prefers-color-scheme: dark)"
	queryLight        = "(prefers-color-scheme: light)"
	queryMoreContrast = "(prefers-contrast: more)"
	queryLessContrast = "(prefers-contrast: less)"
	queryOpaque       = "(prefers-reduced-transparency: reduce)"
	queryStill        = "(prefers-reduced-motion: reduce)"
	queryForced       = "(forced-colors: active)"
	queryFine         = "(pointer: fine)"
	queryCoarse       = "(pointer: coarse)"
	queryAnyFine      = "(any-pointer: fine)"
	queryAnyCoarse    = "(any-pointer: coarse)"
)

func pageSettings(p page) Settings {
	s := Settings{
		HighContrast:        p.matches(queryMoreContrast),
		LessContrast:        p.matches(queryLessContrast),
		ReducedTransparency: p.matches(queryOpaque),
		ReducedMotion:       p.matches(queryStill),
		HasTouch:            p.matches(queryAnyCoarse),
		HasMouse:            p.matches(queryAnyFine),
	}
	switch {
	case p.matches(queryDark):
		s.Scheme = SchemeDark
	case p.matches(queryLight):
		s.Scheme = SchemeLight
	}
	switch {
	case p.matches(queryFine):
		s.PrimaryPointer = PointerFine
	case p.matches(queryCoarse):
		s.PrimaryPointer = PointerCoarse
	default:
		s.PrimaryPointer = PointerNone
	}
	// The text size is the root font size over the usual 16 px.
	if px := p.rootFontSize(); px > 0 {
		s.TextScale = min(max(px/16, 0.5), 4)
	}
	s.Accent, s.HasAccent = cssColor(p.systemColor("AccentColor"))
	if p.matches(queryForced) {
		c := &s.Palette
		for _, e := range []struct {
			name string
			to   *color.RGBA
		}{{"Canvas", &c.Canvas}, {"CanvasText", &c.CanvasText}, {"LinkText", &c.LinkText}, {"GrayText", &c.GrayText},
			{"Highlight", &c.Highlight}, {"HighlightText", &c.HighlightText}, {"ButtonFace", &c.ButtonFace}, {"ButtonText", &c.ButtonText}} {
			*e.to, _ = cssColor(p.systemColor(e.name))
		}
	}
	return s
}

// cssColor reads an opaque computed colour, "rgb(r, g, b)"
// (https://drafts.csswg.org/cssom/#serialize-a-css-component-value).
func cssColor(v string) (color.RGBA, bool) {
	v, ok := strings.CutPrefix(v, "rgb(")
	v, ok2 := strings.CutSuffix(v, ")")
	parts := strings.Split(v, ",")
	if !ok || !ok2 || len(parts) != 3 {
		return color.RGBA{}, false
	}
	var n [3]uint8
	for i, p := range parts {
		x, err := strconv.ParseUint(strings.TrimSpace(p), 10, 8)
		if err != nil {
			return color.RGBA{}, false
		}
		n[i] = uint8(x)
	}
	return color.RGBA{n[0], n[1], n[2], 255}, true
}
