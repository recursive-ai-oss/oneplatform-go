//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"time"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/internal/macmenu"
	"recursiveai.org/go/oneplatform/keys"
)

// Carbon event constants (CarbonEvents.h): four-character codes and kinds.
const (
	classKeyboard  = 'k'<<24 | 'e'<<16 | 'y'<<8 | 'b'
	paramDirect    = '-'<<24 | '-'<<16 | '-'<<8 | '-'
	typeHotKeyID   = 'h'<<24 | 'k'<<16 | 'i'<<8 | 'd'
	hotKeyOurs     = 'O'<<24 | 'P'<<16 | 'l'<<8 | 't'
	hotKeyPressed  = 5
	hotKeyReleased = 6
	// eventNotHandledErr and eventHotKeyExistsErr, as the low 32 bits.
	notHandled  = uint32(0x100000000 - 9874)
	hotKeyInUse = uint32(0x100000000 - 9878)
)

type macHotkey struct {
	id     string
	number uint32
	ref    uintptr
	on     func(ShortcutEvent)
}

// The hotkeys of the process, by the number Carbon reports, and the one event
// handler. Main thread only.
var (
	hotkeyOwners  = map[uint32]*macDesktop{}
	hotkeyNumber  uint32
	hotkeyHandler bool
)

func onHotkey(c *ns.Call) {
	event := c.CArg(1)
	var id [8]byte
	status := uint32(1)
	ns.Buffer(id[:], func(p uintptr) {
		status = uint32(ns.Func("GetEventParameter", []uintptr{event, paramDirect, typeHotKeyID, 0, 8, 0, p}))
	})
	signature, number := binary.LittleEndian.Uint32(id[:4]), binary.LittleEndian.Uint32(id[4:])
	d := hotkeyOwners[number]
	if status != 0 || signature != hotKeyOurs || d == nil {
		c.Return(uintptr(notHandled))
		return
	}
	for _, h := range d.hotkeys {
		if h.number == number {
			pressed := uint32(ns.Func("GetEventKind", []uintptr{event})) == hotKeyPressed
			h.on(ShortcutEvent{ID: h.id, Pressed: pressed, Timestamp: uint64(time.Now().UnixMilli())})
		}
	}
	c.Return(0)
}

func installHotkeyHandler() error {
	if hotkeyHandler {
		return nil
	}
	if err := ns.LoadFramework("Carbon"); err != nil {
		return macUnavailable("Global hotkeys", "the Carbon framework", err)
	}
	fn, err := ns.NewCFunc(onHotkey)
	if err != nil {
		return err
	}
	// Two EventTypeSpec {eventClass, eventKind}.
	var types [16]byte
	for i, kind := range []uint32{hotKeyPressed, hotKeyReleased} {
		binary.LittleEndian.PutUint32(types[8*i:], classKeyboard)
		binary.LittleEndian.PutUint32(types[8*i+4:], kind)
	}
	status := uint32(1)
	ns.Buffer(types[:], func(p uintptr) {
		target := ns.Func("GetApplicationEventTarget", nil)
		status = uint32(ns.Func("InstallEventHandler", []uintptr{target, fn.Fn, 2, p, fn.Data, 0}))
	})
	if status != 0 {
		return macUnavailable("Global hotkeys", fmt.Sprintf("an event handler (status %d)", int32(status)), nil)
	}
	hotkeyHandler = true
	return nil
}

// BindShortcuts registers global hotkeys (Carbon RegisterEventHotKey, which
// needs no permission). macOS has no shortcut chooser, so each Trigger is
// required, in the shortcuts specification's form: CTRL is Control, ALT
// Option, and LOGO, META, SUPER and CMD Command, then a letter, digit,
// punctuation mark, F1 to F24, an arrow, Space, Tab, Return or Escape. A
// letter or mark names the key at its place on a US keyboard, whatever layout
// is selected.
// Presses and releases arrive on [macDesktop.ShortcutEvents] while the
// program pumps events. An empty Trigger is [ErrInvalidShortcut]; a key this
// system does not know, or a chord another program holds, is an
// [*UnavailableError] (the former also matching ErrInvalidShortcut), and the
// shortcuts of the same call bound before it are released again.
func (d *macDesktop) BindShortcuts(ctx context.Context, shortcuts []Shortcut) ([]BoundShortcut, error) {
	bound, _, err := d.bind(ctx, shortcuts, d.shortcuts.push)
	return bound, err
}

// bind registers shortcuts that report to on and returns the numbers Carbon
// knows them by, for release.
func (d *macDesktop) bind(ctx context.Context, shortcuts []Shortcut, on func(ShortcutEvent)) ([]BoundShortcut, []uint32, error) {
	type parsed struct {
		id, text string
		code     int
		mods     uint32
	}
	var ps []parsed
	for _, s := range shortcuts {
		if s.ID == "" || s.Trigger == "" {
			return nil, nil, fmt.Errorf("%w: shortcut %q needs a trigger", ErrInvalidShortcut, s.ID)
		}
		c, err := macmenu.ParseChord(s.Trigger, false)
		if err == nil && (c.Key == keys.KeyUnknown || c.Key.MacVK() < 0) {
			err = errors.New("no such key")
		}
		if err != nil {
			return nil, nil, macUnavailable("Global hotkey "+s.Trigger, "a key this system knows", fmt.Errorf("%w: %v", ErrInvalidShortcut, err))
		}
		ps = append(ps, parsed{s.ID, s.Trigger, c.Key.MacVK(), c.Mods.Carbon()})
	}
	var (
		failed error
		out    []BoundShortcut
		nums   []uint32
	)
	err := d.do(ctx, func() {
		if failed = installHotkeyHandler(); failed != nil {
			return
		}
		start := len(d.hotkeys)
		for _, p := range ps {
			hotkeyNumber++
			var ref [8]byte
			status := uint32(1)
			ns.Buffer(ref[:], func(out uintptr) {
				// EventHotKeyID {signature, id} is passed by value in one register.
				id := uintptr(hotKeyOurs) | uintptr(hotkeyNumber)<<32
				target := ns.Func("GetApplicationEventTarget", nil)
				status = uint32(ns.Func("RegisterEventHotKey", []uintptr{uintptr(p.code), uintptr(p.mods), id, target, 0, out}))
			})
			if status != 0 {
				d.unbindFrom(start)
				requirement := fmt.Sprintf("Carbon to register it (status %d)", int32(status))
				if status == hotKeyInUse {
					requirement = "a chord no other program holds"
				}
				failed, out, nums = macUnavailable("Global hotkey "+p.text, requirement, nil), nil, nil
				return
			}
			hotkeyOwners[hotkeyNumber] = d
			d.hotkeys = append(d.hotkeys, macHotkey{p.id, hotkeyNumber, uintptr(binary.LittleEndian.Uint64(ref[:])), on})
			nums = append(nums, hotkeyNumber)
			out = append(out, BoundShortcut{ID: p.id, Trigger: p.text})
		}
	})
	if err == nil {
		err = failed
	}
	if err != nil {
		return nil, nil, err
	}
	return out, nums, nil
}

func (d *macDesktop) unbindFrom(n int) {
	for _, h := range d.hotkeys[n:] {
		ns.Func("UnregisterEventHotKey", []uintptr{h.ref})
		delete(hotkeyOwners, h.number)
	}
	d.hotkeys = d.hotkeys[:n]
}

func (d *macDesktop) unbindAll() { d.unbindFrom(0) }

// unbind releases the hotkeys with the given numbers. Main thread only.
func (d *macDesktop) unbind(numbers []uint32) {
	d.hotkeys = slices.DeleteFunc(d.hotkeys, func(h macHotkey) bool {
		if !slices.Contains(numbers, h.number) {
			return false
		}
		ns.Func("UnregisterEventHotKey", []uintptr{h.ref})
		delete(hotkeyOwners, h.number)
		return true
	})
}

// UnbindShortcuts releases every hotkey bound so far.
func (d *macDesktop) UnbindShortcuts() { _ = d.soon(d.unbindAll) }

// ShortcutEvents returns the channel of hotkey presses and releases.
func (d *macDesktop) ShortcutEvents() <-chan ShortcutEvent { return d.shortcuts.out }

// PressShortcut sends the system's own hotkey event for the shortcut bound as
// id, exercising the registration and the handler without a keyboard, and
// reports whether there is one.
func (d *macDesktop) PressShortcut(id string) bool {
	sent := false
	_ = d.soon(func() {
		for _, h := range d.hotkeys {
			if h.id != id {
				continue
			}
			var ref, data [8]byte
			binary.LittleEndian.PutUint32(data[:4], hotKeyOurs)
			binary.LittleEndian.PutUint32(data[4:], h.number)
			var event uintptr
			ns.Buffer(ref[:], func(out uintptr) {
				// CreateEvent(allocator, class, kind, EventTime, attributes, out);
				// the time is a double and travels apart from the integers.
				if uint32(ns.Func("CreateEvent", []uintptr{0, classKeyboard, hotKeyPressed, 0, out}, 0)) == 0 {
					event = uintptr(binary.LittleEndian.Uint64(ref[:]))
				}
			})
			if event == 0 {
				return
			}
			ns.Buffer(data[:], func(p uintptr) {
				ns.Func("SetEventParameter", []uintptr{event, paramDirect, typeHotKeyID, 8, p})
			})
			target := ns.Func("GetApplicationEventTarget", nil)
			sent = uint32(ns.Func("SendEventToEventTarget", []uintptr{event, target})) == 0
			ns.Func("ReleaseEvent", []uintptr{event})
			return
		}
	})
	return sent
}
