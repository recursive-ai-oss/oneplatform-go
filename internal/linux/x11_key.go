//go:build linux

package linux

import (
	"context"
	"time"
	"unicode"

	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/xkb"
)

// keyboard is the server's core keyboard mapping: keysyms per keycode and the
// modifier bits the server uses for Num Lock and the third level.
type keyboard struct {
	min, max   x11.KeyCode
	per        int
	syms       []uint32
	numMask    uint16
	level3Mask uint16
}

// Core event state bits.
const (
	stShift = 1 << 0
	stLock  = 1 << 1
	stCtrl  = 1 << 2
)

const (
	keysymNumLock  = 0xff7f
	keysymLevel3   = 0xfe03
	keysymModeSw   = 0xff7e
	keysymKPFirst  = 0xff80
	keysymKPLast   = 0xffbd
	maxKeycodeSpan = 256
)

// loadKeyboard fetches the keysym table and finds the Num Lock and third-level
// modifier bits from the modifier map. The XKB group index of an event's state
// picks the column pair, so layouts with several groups work.
func (b *x11Backend) loadKeyboard(ctx context.Context) {
	setup := b.c.Setup()
	min, max := setup.MinKeycode, setup.MaxKeycode
	if max < min || int(max)-int(min) >= maxKeycodeSpan {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	m, err := b.c.GetKeyboardMapping(cctx, min, uint8(int(max)-int(min)+1))
	if err != nil || m.KeysymsPerKeycode <= 0 || m.KeysymsPerKeycode > 32 {
		return
	}
	b.keymap = keyboard{min: min, max: max, per: m.KeysymsPerKeycode, syms: m.Keysyms}
	per, codes, err := b.c.GetModifierMapping(cctx)
	if err != nil || per <= 0 {
		return
	}
	for mod := 3; mod < 8; mod++ { // Mod1..Mod5 are the indexes 3..7
		for i := 0; i < per && mod*per+i < len(codes); i++ {
			code := codes[mod*per+i]
			if code == 0 {
				continue
			}
			for col := 0; col < b.keymap.per; col++ {
				switch b.keysym(code, col) {
				case keysymNumLock:
					b.keymap.numMask |= 1 << mod
				case keysymLevel3, keysymModeSw:
					b.keymap.level3Mask |= 1 << mod
				}
			}
		}
	}
}

func (b *x11Backend) keysym(code x11.KeyCode, col int) uint32 {
	k := &b.keymap
	if code < k.min || code > k.max || col >= k.per {
		return 0
	}
	i := (int(code)-int(k.min))*k.per + col
	if i >= len(k.syms) {
		return 0
	}
	return k.syms[i]
}

// resolve returns the keysym a key press selects under the event state and
// the text it types, following the core protocol's rules: shift, caps lock and
// num lock choose among the columns of the keycode's row, a second column pair
// holds the second group, and the columns after those hold levels three and
// four.
func (b *x11Backend) resolve(code x11.KeyCode, state uint16) (sym uint32, text string) {
	k := &b.keymap
	if k.per == 0 {
		return 0, ""
	}
	base := int(state>>13&3) * 2
	if k.level3Mask != 0 && state&k.level3Mask != 0 {
		base = 4
	}
	if base+1 >= k.per {
		base = 0
	}
	s0 := b.keysym(code, base)
	s1 := b.keysym(code, base+1)
	if s1 == 0 {
		s1 = s0
	}
	if s0 == 0 {
		return 0, ""
	}
	shift, caps := state&stShift != 0, state&stLock != 0
	switch {
	case s1 >= keysymKPFirst && s1 <= keysymKPLast:
		if k.numMask != 0 && state&k.numMask != 0 && !shift {
			sym = s1
		} else {
			sym = s0
		}
	case !shift && !caps:
		sym = s0
	case shift && !caps:
		sym = s1
	case caps && !shift:
		sym = s0
		if r, ok := xkb.Keysym(sym).Rune(); ok && unicode.IsLower(r) {
			return sym, string(unicode.ToUpper(r))
		}
	default:
		sym = s1
		if r, ok := xkb.Keysym(sym).Rune(); ok && unicode.IsUpper(r) {
			return sym, string(unicode.ToLower(r))
		}
	}
	r, ok := xkb.Keysym(sym).Rune()
	if !ok || r < 0x20 || r == 0x7f || unicode.IsControl(r) {
		return sym, ""
	}
	return sym, string(r)
}

// modifiersFor converts the modifier bits the server reports with an event,
// which describe the keyboard just before the event.
func (b *x11Backend) modifiersFor(state uint16) keys.Modifiers {
	var m keys.Modifiers
	if state&stShift != 0 {
		m |= keys.Shift
	}
	if state&stCtrl != 0 {
		m |= keys.Control
	}
	if state&(1<<3) != 0 { // Mod1 is Alt
		m |= keys.Alt
	}
	if state&(1<<6) != 0 { // Mod4 is Super
		m |= keys.Meta
	}
	if state&stLock != 0 {
		m |= keys.CapsLock
	}
	if b.keymap.numMask != 0 && state&b.keymap.numMask != 0 {
		m |= keys.NumLock
	}
	return m
}

func (b *x11Backend) onKey(w *x11Win, e *x11.KeyEvent) {
	if e.SentByClient {
		return
	}
	b.now = e.Time
	b.lastKey = e.Time
	key := keys.FromEvdev(int(e.Keycode) - 8)
	down := !e.Release
	ke := b.keyst.Key(key, down)
	mods := b.modifiersFor(e.State)
	if key != keys.KeyUnknown {
		b.sink(event.Key{Target: event.Target{Window: w.id}, Key: key, Modifiers: mods, Down: down, Repeat: down && ke.Repeat})
	}
	if down && !w.imeActive() && mods&(keys.Control|keys.Alt|keys.Meta) == 0 {
		sym, t := b.resolve(e.Keycode, e.State)
		if t = b.compose.feed(sym, t); t != "" {
			b.sink(event.Text{Target: event.Target{Window: w.id}, Text: t})
		}
	}
}
