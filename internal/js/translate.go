// Package jsbackend is the browser window system: one canvas, Pointer Events,
// UI Events keyboard and composition, the async Clipboard API, the Gamepad API
// and CPU presentation through putImageData. The portable parts, which turn
// page values into the library's events, build everywhere so they can be
// tested and fuzzed without a browser; the syscall/js half builds for
// GOOS=js GOARCH=wasm only.
package jsbackend

import (
	"math"
	"strings"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/keys"
)

// Limits on values that come from the page. A page script can hand the
// library anything, so every length is checked before it is used.
const (
	// MaxClipboardBytes is the largest text the browser clipboard moves.
	MaxClipboardBytes = 4 << 20
	// maxPads is the number of pad slots read from navigator.getGamepads.
	maxPads = 16
	// maxPadButtons and maxPadAxes bound one pad's arrays.
	maxPadButtons = 64
	maxPadAxes    = 16
)

// pointerButton maps MouseEvent.button to a button (UI Events 3.5.1.1).
func pointerButton(b int) (event.Button, bool) {
	switch b {
	case 0:
		return event.ButtonLeft, true
	case 1:
		return event.ButtonMiddle, true
	case 2:
		return event.ButtonRight, true
	case 3:
		return event.ButtonBack, true
	case 4:
		return event.ButtonForward, true
	}
	return 0, false
}

// modifiers builds the held-modifier set from a keyboard or pointer event's
// modifier states (KeyboardEvent.getModifierState, UI Events 3.8).
func modifiers(shift, ctrl, alt, meta, caps, num bool) keys.Modifiers {
	var m keys.Modifiers
	if shift {
		m |= keys.Shift
	}
	if ctrl {
		m |= keys.Control
	}
	if alt {
		m |= keys.Alt
	}
	if meta {
		m |= keys.Meta
	}
	if caps {
		m |= keys.CapsLock
	}
	if num {
		m |= keys.NumLock
	}
	return m
}

// wheelNotches converts WheelEvent deltas to notches, the unit event.Scroll
// uses. A notch is 100 pixels in pixel mode (the size Chrome reports for one
// click of a wheel), one line in line mode and ten lines in page mode. DY is
// positive when the wheel turns away from the user, which is a negative
// WheelEvent.deltaY; DX is positive towards the right like deltaX.
func wheelNotches(dx, dy float64, mode int) (float32, float32) {
	div := 100.0
	switch mode {
	case 1:
		div = 1
	case 2:
		div = 0.1
	}
	return finite32(dx / div), finite32(-dy / div)
}

func finite32(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(v)
}

// textInputHints maps the keyboard type, return key and autocorrect values of
// a text input request to the attributes of the page's hidden field (HTML
// 6.8.x inputmode, enterkeyhint, autocorrect). Keyboard values are, in order,
// text, email, number, phone, url and password; return key values default,
// done, go, next, search, send and new line.
func textInputHints(keyboard, returnKey int, autocorrect bool) (inputMode, typ, enterKeyHint, autocorr string) {
	typ = "text"
	switch keyboard {
	case 1:
		inputMode = "email"
	case 2:
		inputMode = "decimal"
	case 3:
		inputMode = "tel"
	case 4:
		inputMode = "url"
	case 5:
		typ = "password"
	}
	switch returnKey {
	case 1:
		enterKeyHint = "done"
	case 2:
		enterKeyHint = "go"
	case 3:
		enterKeyHint = "next"
	case 4:
		enterKeyHint = "search"
	case 5:
		enterKeyHint = "send"
	case 6:
		enterKeyHint = "enter"
	}
	autocorr = "off"
	if autocorrect {
		autocorr = "on"
	}
	return
}

// clipText bounds a string from the page to max bytes without cutting a
// UTF-8 sequence.
func clipText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !validTail(s) {
		s = s[:len(s)-1]
	}
	return s
}

func validTail(s string) bool {
	// Walk back over continuation bytes to the lead and check the sequence is whole.
	i := len(s) - 1
	for i > 0 && s[i]&0xC0 == 0x80 {
		i--
	}
	want := 1
	switch b := s[i]; {
	case b >= 0xF0:
		want = 4
	case b >= 0xE0:
		want = 3
	case b >= 0xC0:
		want = 2
	}
	return len(s)-i >= want
}

// padButton is one entry of Gamepad.buttons.
type padButton struct {
	Pressed bool
	Value   float64
}

// padSnapshot is what navigator.getGamepads reports for one slot (Gamepad API
// 6, the Gamepad interface).
type padSnapshot struct {
	Index     int
	Connected bool
	ID        string
	Mapping   string
	Buttons   []padButton
	Axes      []float64
}

// standardButtons is the Standard Gamepad layout's button order (Gamepad API
// 9, Table "Standard Gamepad buttons"); the two triggers, indexes 6 and 7, are
// axes here and carry no button.
var standardButtons = [...]struct {
	b   gamepad.Button
	set bool
}{
	0: {gamepad.South, true}, 1: {gamepad.East, true}, 2: {gamepad.West, true}, 3: {gamepad.North, true},
	4: {gamepad.LeftShoulder, true}, 5: {gamepad.RightShoulder, true},
	8: {gamepad.Back, true}, 9: {gamepad.Start, true}, 10: {gamepad.LeftStick, true}, 11: {gamepad.RightStick, true},
	12: {gamepad.DPadUp, true}, 13: {gamepad.DPadDown, true}, 14: {gamepad.DPadLeft, true}, 15: {gamepad.DPadRight, true},
	16: {gamepad.Guide, true},
}

// state converts a snapshot to the standard layout. A pad whose mapping is
// not "standard" is read as if it were, as the library documents; arrays are
// read up to their limits and short ones leave the rest at rest.
func (s padSnapshot) state(dz gamepad.DeadZones) gamepad.State {
	var st gamepad.State
	for i, b := range s.Buttons {
		if i >= maxPadButtons {
			break
		}
		switch {
		case i == 6:
			st = st.SetAxis(gamepad.LeftTrigger, b.Value)
		case i == 7:
			st = st.SetAxis(gamepad.RightTrigger, b.Value)
		case i < len(standardButtons) && standardButtons[i].set:
			st = st.SetButton(standardButtons[i].b, b.Pressed)
		}
	}
	for i, v := range s.Axes {
		if i >= 4 || i >= maxPadAxes {
			break
		}
		st = st.SetAxis(gamepad.Axis(i), v)
	}
	return dz.Filter(st)
}

// padSet follows the pads the page reports and turns each poll into events.
type padSet struct {
	pads  gamepad.Pads
	byIdx map[int]gamepad.PadID
	last  map[int]string
	dz    gamepad.DeadZones
}

// newPadSet follows pads with the given dead zones, fractions of full travel.
func newPadSet(stick, trigger float32) *padSet {
	return &padSet{byIdx: map[int]gamepad.PadID{}, last: map[int]string{}, dz: gamepad.DeadZones{Stick: float64(stick), Trigger: float64(trigger)}}
}

// poll applies one reading of every slot and returns the resulting events in
// slot order: connections, then changes, then disconnections of vanished pads.
func (ps *padSet) poll(snaps []padSnapshot) []event.Event {
	var out []event.Event
	seen := map[int]bool{}
	for _, s := range snaps {
		if !s.Connected || s.Index < 0 || s.Index >= maxPads {
			continue
		}
		seen[s.Index] = true
		id, known := ps.byIdx[s.Index]
		if known && ps.last[s.Index] != s.ID {
			// A different device took the slot between two polls.
			out = ps.append(out, mustEvents(ps.pads.Disconnect(id)), gamepad.PadID(s.Index))
			delete(ps.byIdx, s.Index)
			known = false
		}
		if !known {
			name := clipText(s.ID, 256)
			nid, evs, err := ps.pads.Connect(name, s.Mapping == "standard", false)
			if err != nil {
				continue
			}
			ps.byIdx[s.Index], ps.last[s.Index] = nid, s.ID
			out = ps.append(out, evs, gamepad.PadID(s.Index))
			id = nid
		}
		evs, err := ps.pads.Update(id, s.state(ps.dz))
		if err == nil {
			out = ps.append(out, evs, gamepad.PadID(s.Index))
		}
	}
	for idx, id := range ps.byIdx {
		if !seen[idx] {
			out = ps.append(out, mustEvents(ps.pads.Disconnect(id)), gamepad.PadID(idx))
			delete(ps.byIdx, idx)
			delete(ps.last, idx)
		}
	}
	return out
}

func mustEvents(e []gamepad.Event, _ error) []gamepad.Event { return e }

// append converts pad events to window events; pad is the slot index, which
// is the number programs see.
func (ps *padSet) append(out []event.Event, evs []gamepad.Event, pad gamepad.PadID) []event.Event {
	for _, e := range evs {
		switch e.Kind {
		case gamepad.Connected:
			name := ""
			if p, ok := ps.pads.Pad(e.Pad); ok {
				name = p.Name
			}
			out = append(out, event.GamepadConnected{Pad: pad, Name: name})
		case gamepad.Disconnected:
			out = append(out, event.GamepadDisconnected{Pad: pad})
		case gamepad.ButtonDown, gamepad.ButtonUp:
			out = append(out, event.GamepadButton{Pad: pad, Button: e.Button, Down: e.Kind == gamepad.ButtonDown})
		case gamepad.AxisMoved:
			out = append(out, event.GamepadAxis{Pad: pad, Axis: e.Axis, Value: float32(e.Value)})
		}
	}
	return out
}

// info returns a connected slot's pad.
func (ps *padSet) info(idx int) (gamepad.Pad, bool) {
	id, ok := ps.byIdx[idx]
	if !ok {
		return gamepad.Pad{}, false
	}
	return ps.pads.Pad(id)
}

// rect is a pixel rectangle.
type rect struct{ x, y, w, h int }

// damageRects returns the parts of a frame to draw on a canvas of cw by ch
// pixels: each damage rectangle clipped to both, or the whole frame when none
// is given. Empty results are dropped.
func damageRects(f backend.Frame, cw, ch int) []rect {
	fw, fh := min(f.Width, cw), min(f.Height, ch)
	if len(f.Damage) == 0 {
		if fw <= 0 || fh <= 0 {
			return nil
		}
		return []rect{{0, 0, fw, fh}}
	}
	var out []rect
	for _, d := range f.Damage {
		x0, y0 := max(d.X, 0), max(d.Y, 0)
		x1, y1 := min(d.X+d.Width, fw), min(d.Y+d.Height, fh)
		if x1 > x0 && y1 > y0 {
			out = append(out, rect{x0, y0, x1 - x0, y1 - y0})
		}
	}
	return out
}

// rgbaFromBGRA converts the part r of a frame, premultiplied BGRA, to the
// straight RGBA that ImageData holds (HTML 4.12.5.1.15), reusing dst.
func rgbaFromBGRA(dst []byte, f backend.Frame, r rect) []byte {
	n := r.w * r.h * 4
	if cap(dst) < n {
		dst = make([]byte, n)
	}
	dst = dst[:n]
	stride := f.Stride
	if stride == 0 {
		stride = f.Width * 4
	}
	o := 0
	for y := r.y; y < r.y+r.h; y++ {
		row := f.Pix[y*stride+r.x*4 : y*stride+(r.x+r.w)*4]
		for i := 0; i < len(row); i += 4 {
			b, g, rr, a := row[i], row[i+1], row[i+2], row[i+3]
			if a != 255 {
				if a == 0 {
					b, g, rr = 0, 0, 0
				} else {
					b, g, rr = unpremul(b, a), unpremul(g, a), unpremul(rr, a)
				}
			}
			dst[o], dst[o+1], dst[o+2], dst[o+3] = rr, g, b, a
			o += 4
		}
	}
	return dst
}

func unpremul(c, a byte) byte {
	v := (int(c)*255 + int(a)/2) / int(a)
	if v > 255 {
		v = 255
	}
	return byte(v)
}

// allowedActions reads DataTransfer.effectAllowed (HTML, drag and drop).
func allowedActions(s string) event.DragAction {
	switch s {
	case "none":
		return event.DragNone
	case "copy":
		return event.DragCopy
	case "move":
		return event.DragMove
	case "link":
		return event.DragLink
	case "copyMove":
		return event.DragCopy | event.DragMove
	case "copyLink":
		return event.DragCopy | event.DragLink
	case "linkMove":
		return event.DragLink | event.DragMove
	}
	return event.DragCopy | event.DragMove | event.DragLink
}

// withoutFiles drops the file: addresses of a text/uri-list: a page has no
// files by path, and another page's text must not pass for them.
func withoutFiles(list string) string {
	var kept []string
	for _, line := range strings.Split(list, "\n") {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "file:") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
