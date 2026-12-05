//go:build unix

package x11

import (
	"testing"
)

// TestCoreInputAndMessageEvents drives core events from a real server:
// pointer and key input through XTEST, focus, property, selection and
// client messages, and checks each decoded field.
func TestCoreInputAndMessageEvents(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	root := c.Setup().Screens[0].Root
	win, _ := c.NewWindowID()
	mask := MaskKeyPress | MaskKeyRelease | MaskButtonPress | MaskButtonRelease | MaskPointerMotion |
		MaskEnterWindow | MaskLeaveWindow | MaskFocusChange | MaskPropertyChange | MaskStructureNotify
	if err := c.CreateWindow(win, CreateWindowParams{Parent: root, X: 0, Y: 0, Width: 400, Height: 300,
		Attrs: WindowAttributes{Mask: CWEventMask | CWOverrideRedirect, EventMask: mask, OverrideRedirect: true}}); err != nil {
		t.Fatal(err)
	}
	c.MapWindow(win)
	c.SetInputFocus(win, RevertToPointerRoot, CurrentTime)
	waitEvent(t, c, func(e *FocusEvent) bool { return !e.Out && e.Event == win })

	xtestFakeInput(t, c, 6, 0, 100, 50)
	en := waitEvent(t, c, func(e *CrossingEvent) bool { return !e.Leave && e.Event == win })
	if en.EventX != 100 || en.EventY != 50 || !en.SameScreen {
		t.Errorf("Enter = %+v", en)
	}
	xtestFakeInput(t, c, 6, 0, 120, 60)
	mo := waitEvent(t, c, func(e *MotionEvent) bool { return e.EventX == 120 })
	if mo.EventY != 60 || mo.RootX != 120 || mo.Event != win || mo.Root != root {
		t.Errorf("Motion = %+v", mo)
	}
	xtestFakeInput(t, c, 4, 1, 0, 0)
	bp := waitEvent(t, c, func(e *ButtonEvent) bool { return !e.Release })
	if bp.Button != 1 || bp.EventX != 120 || bp.State != 0 {
		t.Errorf("ButtonPress = %+v", bp)
	}
	xtestFakeInput(t, c, 5, 1, 0, 0)
	br := waitEvent(t, c, func(e *ButtonEvent) bool { return e.Release })
	if br.State&StateButton1 == 0 {
		t.Errorf("ButtonRelease state = %#x, want Button1 set", br.State)
	}
	xtestFakeInput(t, c, 2, 38, 0, 0) // 'a' on the evdev keymap
	kp := waitEvent(t, c, func(e *KeyEvent) bool { return !e.Release })
	if kp.Keycode != 38 || kp.Event != win {
		t.Errorf("KeyPress = %+v", kp)
	}
	xtestFakeInput(t, c, 3, 38, 0, 0)
	waitEvent(t, c, func(e *KeyEvent) bool { return e.Release })

	xtestFakeInput(t, c, 6, 0, 600, 400) // leave the window
	lv := waitEvent(t, c, func(e *CrossingEvent) bool { return e.Leave })
	if lv.Event != win {
		t.Errorf("Leave = %+v", lv)
	}

	// Property change and the PropertyNotify for it.
	atom, _ := c.InternAtom(ctx, "_X11TEST", false)
	c.SetPropertyString(win, atom, AtomString, "v")
	pn := waitEvent(t, c, func(e *PropertyNotifyEvent) bool { return e.Atom == atom })
	if pn.Window != win || pn.Deleted {
		t.Errorf("PropertyNotify = %+v", pn)
	}
	c.DeleteProperty(win, atom)
	if pd := waitEvent(t, c, func(e *PropertyNotifyEvent) bool { return e.Atom == atom }); !pd.Deleted {
		t.Errorf("deleting PropertyNotify = %+v", pd)
	}

	// ClientMessage sent to ourselves through the server, with the SendEvent bit.
	typ, _ := c.InternAtom(ctx, "_X11TEST_MSG", false)
	if err := c.SendClientMessage(win, 0, win, typ, 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	cm := waitEvent(t, c, func(e *ClientMessageEvent) bool { return e.Type == typ })
	if w := cm.Words32(); cm.Format != 32 || w != [5]uint32{1, 2, 3, 0, 0} || !cm.SentByClient || cm.Window != win {
		t.Errorf("ClientMessage = %+v %v", cm, w)
	}

	// With no selection owner, the conversion is refused: Property None.
	sel, _ := c.InternAtom(ctx, "_X11TEST_SEL", false)
	c.ConvertSelection(win, sel, AtomString, atom, CurrentTime)
	sn := waitEvent(t, c, func(e *SelectionNotifyEvent) bool { return e.Selection == sel })
	if sn.Property != 0 || sn.Requestor != win {
		t.Errorf("SelectionNotify = %+v", sn)
	}

	// Keyboard mapping and modifier mapping decode.
	set := c.Setup()
	km, err := c.GetKeyboardMapping(ctx, set.MinKeycode, uint8(set.MaxKeycode-set.MinKeycode+1))
	if err != nil || km.KeysymsPerKeycode < 2 || len(km.Keysyms) != km.KeysymsPerKeycode*int(set.MaxKeycode-set.MinKeycode+1) {
		t.Fatalf("keyboard mapping: %+v %v", km, err)
	}
	if got := km.Keysyms[(38-int(set.MinKeycode))*km.KeysymsPerKeycode]; got != 'a' {
		t.Errorf("keysym of keycode 38 = %#x, want 'a'", got)
	}
	per, codes, err := c.GetModifierMapping(ctx)
	if err != nil || per == 0 || len(codes) != 8*per {
		t.Fatalf("modifier mapping: %d %v %v", per, codes, err)
	}
	q, err := c.QueryPointer(ctx, win)
	if err != nil || q.RootX != 600 || q.RootY != 400 {
		t.Fatalf("QueryPointer = %+v, %v", q, err)
	}
	_, dx, dy, same, err := c.TranslateCoordinates(ctx, root, win, 50, 60)
	if err != nil || !same || dx != 50 || dy != 60 {
		t.Fatalf("TranslateCoordinates = %v %v %v %v", dx, dy, same, err)
	}
}
