package placement

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// State is a window's presentation state in a stored placement.
type State uint8

// The window states.
const (
	// Normal is an ordinary window at its own size.
	Normal State = iota
	// Maximized fills the work area.
	Maximized
	// Fullscreen fills the whole screen.
	Fullscreen
)

// String returns "normal", "maximized" or "fullscreen".
func (s State) String() string {
	switch s {
	case Maximized:
		return "maximized"
	case Fullscreen:
		return "fullscreen"
	}
	return "normal"
}

// ParseState reads a state by its String name.
func ParseState(s string) (State, error) {
	switch s {
	case "normal":
		return Normal, nil
	case "maximized":
		return Maximized, nil
	case "fullscreen":
		return Fullscreen, nil
	}
	return Normal, fmt.Errorf("placement: unknown window state %q", s)
}

// Window is a window's stored position, size and state: what an application
// saves on exit and restores on the next start. When HasPosition is false
// only the size and state are meaningful (a window system that lets a program
// size but not position its windows, such as a Wayland compositor). X and Y
// are desktop pixels; Width and Height are logical pixels.
type Window struct {
	// X and Y are the desktop position, Width and Height the size.
	X, Y          int
	Width, Height int
	State         State
	HasPosition   bool
}

// SizeOnly returns a placement that carries no position.
func SizeOnly(width, height int, state State) Window {
	return Window{Width: width, Height: height, State: state}
}

// Bounds returns the window's rectangle.
func (w Window) Bounds() Rect { return Rect{w.X, w.Y, w.Width, w.Height} }

// MaxStoredSize is the largest width or height ParseWindow accepts.
const MaxStoredSize = 65535

// ErrInvalidPlacement is wrapped by the error ParseWindow returns for text
// that is not a placement.
var ErrInvalidPlacement = errors.New("placement: invalid window placement")

// Format returns the text form "x,y,WxH,state"; a placement without a
// position writes "-,-" for x and y. ParseWindow reads it back.
func (w Window) Format() string {
	pos := "-,-"
	if w.HasPosition {
		pos = strconv.Itoa(w.X) + "," + strconv.Itoa(w.Y)
	}
	return pos + "," + strconv.Itoa(w.Width) + "x" + strconv.Itoa(w.Height) + "," + w.State.String()
}

// ParseWindow reads the text form written by Format. Positions are 32-bit
// integers; each size is 1 to MaxStoredSize. Stored text is outside input, so
// anything else is an error wrapping ErrInvalidPlacement, never a panic.
func ParseWindow(text string) (Window, error) {
	bad := func() (Window, error) { return Window{}, fmt.Errorf("%w: %q", ErrInvalidPlacement, truncate(text)) }
	parts := strings.Split(text, ",")
	if len(parts) != 4 {
		return bad()
	}
	var w Window
	if !(parts[0] == "-" && parts[1] == "-") {
		x, ok1 := parseCoord(parts[0])
		y, ok2 := parseCoord(parts[1])
		if !ok1 || !ok2 {
			return bad()
		}
		w.X, w.Y, w.HasPosition = x, y, true
	}
	ws, hs, found := strings.Cut(parts[2], "x")
	if !found {
		return bad()
	}
	var ok bool
	if w.Width, ok = parseSize(ws); !ok {
		return bad()
	}
	if w.Height, ok = parseSize(hs); !ok {
		return bad()
	}
	st, err := ParseState(parts[3])
	if err != nil {
		return bad()
	}
	w.State = st
	return w, nil
}

func truncate(s string) string {
	if len(s) > 64 {
		return s[:64] + "..."
	}
	return s
}

// plainInt accepts an optional '-' and up to ten digits: no '+', no spaces.
func plainInt(s string) bool {
	s = strings.TrimPrefix(s, "-")
	if s == "" || len(s) > 11 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseCoord(s string) (int, bool) {
	if !plainInt(s) {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 32)
	return int(v), err == nil
}

func parseSize(s string) (int, bool) {
	if !plainInt(s) || s[0] == '-' {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 32)
	if err != nil || v < 1 || v > MaxStoredSize {
		return 0, false
	}
	return int(v), true
}

// A window is reachable when at least this much of it lies on a screen:
// enough to grab its title bar and drag it back (or all of it, if smaller).
const (
	minVisibleWidth  = 50
	minVisibleHeight = 25
)

// ClampTo returns the placement made safe for the screens connected now (their
// work areas, the primary first). A window that is still reachable is returned
// unchanged, even when it hangs off a screen edge. A window on no screen moves
// onto the nearest one, the primary on a tie. A window larger than its screen
// shrinks to it and is moved inside along the shrunk axis. A placement without
// a position keeps none and is only shrunk to the primary screen. With no
// screens nothing changes.
func (w Window) ClampTo(screens []Rect) Window {
	if len(screens) == 0 {
		return w
	}
	if !w.HasPosition {
		w.Width = min(w.Width, max(screens[0].Width, 1))
		w.Height = min(w.Height, max(screens[0].Height, 1))
		return w
	}
	r := w.Bounds()
	s := screens[bestScreen(r, screens)]
	shrunkW, shrunkH := r.Width > s.Width, r.Height > s.Height
	r.Width, r.Height = min(r.Width, s.Width), min(r.Height, s.Height)
	lost := !reachable(r, screens)
	if lost || shrunkW {
		r.X = min(max(r.X, s.X), s.Right()-r.Width)
	}
	if lost || shrunkH {
		r.Y = min(max(r.Y, s.Y), s.Bottom()-r.Height)
	}
	w.X, w.Y, w.Width, w.Height = r.X, r.Y, r.Width, r.Height
	return w
}

// reachable reports whether enough of r is on some screen.
func reachable(r Rect, screens []Rect) bool {
	nw, nh := min(r.Width, minVisibleWidth), min(r.Height, minVisibleHeight)
	for _, s := range screens {
		if o := r.Intersect(s); !o.Empty() && o.Width >= nw && o.Height >= nh {
			return true
		}
	}
	return false
}

// bestScreen picks the screen holding most of r, or the nearest one when r is
// on none. Ties go to the earlier screen.
func bestScreen(r Rect, screens []Rect) int {
	best, bestArea := -1, 0
	for i, s := range screens {
		o := r.Intersect(s)
		if a := o.Width * o.Height; a > bestArea {
			best, bestArea = i, a
		}
	}
	if best >= 0 {
		return best
	}
	best = 0
	bestDist := -1
	for i, s := range screens {
		dx := max(s.X-r.Right(), r.X-s.Right(), 0)
		dy := max(s.Y-r.Bottom(), r.Y-s.Bottom(), 0)
		if d := dx*dx + dy*dy; bestDist < 0 || d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}
