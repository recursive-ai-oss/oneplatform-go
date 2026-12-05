//go:build unix

package x11

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestConnectWithCookie(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	set := c.Setup()
	if len(set.Screens) != 1 || set.Screens[0].WidthPixels != 800 || set.Screens[0].HeightPixels != 600 {
		t.Fatalf("screen = %+v", set.Screens)
	}
	if set.Screens[0].RootDepth != 24 || set.Vendor == "" {
		t.Fatalf("setup = %+v", set)
	}
	if !c.bigReq.Load() {
		t.Error("BIG-REQUESTS was not enabled")
	}
	exts, err := c.ListExtensions(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MIT-SHM", "RANDR", "XInputExtension", "XKEYBOARD", "BIG-REQUESTS"} {
		if !contains(exts, want) {
			t.Errorf("extension %s missing from %v", want, exts)
		}
	}
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

func TestConnectWrongCookieIsRefused(t *testing.T) {
	s := startXvfb(t)
	bad := bytes.Repeat([]byte{0xAA}, 16)
	_, err := Dial(testCtx(t), s.Display, WithAuth("MIT-MAGIC-COOKIE-1", bad))
	var ce *ConnectError
	if !errors.As(err, &ce) || ce.Reason == "" {
		t.Fatalf("Dial with a wrong cookie = %v, want *ConnectError with a reason", err)
	}
	t.Logf("refused: %v", err)
}

func TestWindowExposeConfigureAndProperties(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	root := c.Setup().Screens[0].Root
	id, err := c.NewWindowID()
	if err != nil {
		t.Fatal(err)
	}
	err = c.CreateWindow(id, CreateWindowParams{Parent: root, X: 10, Y: 20, Width: 200, Height: 100,
		Attrs: WindowAttributes{Mask: CWBackPixel | CWEventMask, BackPixel: 0x336699,
			EventMask: MaskExposure | MaskStructureNotify}})
	if err != nil {
		t.Fatal(err)
	}
	// Properties: WM_NAME is a predefined atom, _NET_WM_NAME is interned.
	wmName, err := c.InternAtom(ctx, "WM_NAME", false)
	if err != nil || wmName != AtomWMName {
		t.Fatalf("WM_NAME = %d, %v; want %d", wmName, err, AtomWMName)
	}
	netName, err := c.InternAtom(ctx, "_NET_WM_NAME", false)
	if err != nil || netName <= 68 {
		t.Fatalf("_NET_WM_NAME = %d, %v", netName, err)
	}
	utf8, err := c.InternAtom(ctx, "UTF8_STRING", false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.GetAtomName(ctx, netName); err != nil || got != "_NET_WM_NAME" {
		t.Fatalf("GetAtomName = %q, %v", got, err)
	}
	if err := c.SetPropertyString(id, wmName, AtomString, "plain title"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPropertyString(id, netName, utf8, "título ✓"); err != nil {
		t.Fatal(err)
	}
	if err := c.MapWindow(id); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, c, func(e *MapNotifyEvent) bool { return e.Window == id })
	exp := waitEvent(t, c, func(e *ExposeEvent) bool { return e.Window == id })
	if exp.Width != 200 || exp.Height != 100 {
		t.Errorf("Expose = %+v", exp)
	}

	if err := c.ConfigureWindow(id, WindowConfig{Mask: ConfigWidth | ConfigHeight, Width: 300, Height: 150}); err != nil {
		t.Fatal(err)
	}
	cn := waitEvent(t, c, func(e *ConfigureNotifyEvent) bool { return e.Window == id && e.Width == 300 })
	if cn.Height != 150 || cn.X != 10 || cn.Y != 20 {
		t.Errorf("ConfigureNotify = %+v", cn)
	}
	g, err := c.GetGeometry(ctx, id.Drawable())
	if err != nil || g.Width != 300 || g.Height != 150 || g.Depth != 24 {
		t.Fatalf("GetGeometry = %+v, %v", g, err)
	}
	p, err := c.GetProperty(ctx, id, netName, utf8, 0, 100, false)
	if err != nil || string(p.Value) != "título ✓" || p.Format != 8 || p.Type != utf8 {
		t.Fatalf("GetProperty = %+v, %v", p, err)
	}
	p, err = c.GetProperty(ctx, id, wmName, 0, 0, 100, false)
	if err != nil || string(p.Value) != "plain title" {
		t.Fatalf("GetProperty WM_NAME = %+v, %v", p, err)
	}
	props, err := c.ListProperties(ctx, id)
	if err != nil || len(props) != 2 {
		t.Fatalf("ListProperties = %v, %v", props, err)
	}
	tree, err := c.QueryTree(ctx, root)
	if err != nil || !hasWindow(tree.Children, id) {
		t.Fatalf("QueryTree = %+v, %v", tree, err)
	}
	attrs, err := c.GetWindowAttributes(ctx, id)
	if err != nil || attrs.MapState != MapViewable {
		t.Fatalf("GetWindowAttributes = %+v, %v", attrs, err)
	}
	if err := c.DestroyWindow(id); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, c, func(e *DestroyNotifyEvent) bool { return e.Window == id })
}

func hasWindow(l []Window, w Window) bool {
	for _, v := range l {
		if v == w {
			return true
		}
	}
	return false
}

func TestErrorsAreValues(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	_, err := c.GetGeometry(ctx, Drawable(0xdeadbee))
	var xe *Error
	if !errors.As(err, &xe) || xe.Code != BadDrawable || xe.Major != opGetGeometry || xe.BadValue != 0xdeadbee {
		t.Fatalf("GetGeometry error = %v", err)
	}
	// A request without a reply fails asynchronously, in order, as an event.
	if err := c.MapWindow(Window(0xbad1d)); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	ev, ok := c.Poll()
	xe, isErr := ev.(*Error)
	if !ok || !isErr || xe.Code != BadWindow || xe.Major != opMapWindow {
		t.Fatalf("queued event = %#v", ev)
	}
}

func TestCallHonoursContext(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.GetInputFocus(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// The connection is still usable and the late reply was dropped.
	if err := c.Sync(testCtx(t)); err != nil {
		t.Fatal(err)
	}
}

func TestSHMFdAttachPutImageGetImage(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	shm, err := InitSHM(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if !shm.SupportsFD() {
		t.Skipf("server's MIT-SHM %d.%d has no file descriptor attach", shm.Major, shm.Minor)
	}
	const w, h = 64, 48
	size := w * h * 4
	f := tempShmFile(t, size)
	mem, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Munmap(mem) })
	for y := range h {
		for x := range w { // BGRX; the pad byte stays zero
			i := 4 * (y*w + x)
			mem[i], mem[i+1], mem[i+2], mem[i+3] = byte(x*4), byte(y*5), byte(x+y), 0
		}
	}
	seg := SHMSeg(mustID(t, c))
	if err := shm.AttachFd(seg, f, false); err != nil {
		t.Fatal(err)
	}
	pm, _ := c.NewPixmapID()
	root := c.Setup().Screens[0].Root
	if err := c.CreatePixmap(pm, 24, root.Drawable(), w, h); err != nil {
		t.Fatal(err)
	}
	gc, _ := c.NewGCID()
	if err := c.CreateGC(gc, pm.Drawable(), GCValues{}); err != nil {
		t.Fatal(err)
	}
	err = shm.PutImage(SHMPutImageParams{Drawable: pm.Drawable(), GC: gc, TotalWidth: w, TotalHeight: h,
		SrcWidth: w, SrcHeight: h, Depth: 24, Format: ImageZPixmap, SendEvent: true, Seg: seg})
	if err != nil {
		t.Fatal(err)
	}
	done := waitEvent(t, c, func(e *SHMCompletionEvent) bool { return e.Seg == seg })
	if done.Drawable != pm.Drawable() {
		t.Errorf("completion = %+v", done)
	}
	img, err := c.GetImage(ctx, ImageZPixmap, pm.Drawable(), 0, 0, w, h, 0xffffffff)
	if err != nil {
		t.Fatal(err)
	}
	if img.Depth != 24 || !bytes.Equal(img.Data, mem) {
		t.Fatalf("GetImage returned %d bytes, equal=%v (depth %d)", len(img.Data), bytes.Equal(img.Data, mem), img.Depth)
	}
	// And the other direction: the server writes the pixmap into the segment.
	for i := range mem {
		mem[i] = 0xEE
	}
	if _, n, err := shm.GetImage(ctx, pm.Drawable(), 0, 0, w, h, 0xffffffff, ImageZPixmap, seg, 0); err != nil || int(n) != size {
		t.Fatalf("SHM GetImage = %d, %v", n, err)
	}
	for y := range h {
		for x := range w {
			i := 4 * (y*w + x)
			if mem[i] != byte(x*4) || mem[i+1] != byte(y*5) || mem[i+2] != byte(x+y) {
				t.Fatalf("segment pixel (%d,%d) = % x", x, y, mem[i:i+3])
			}
		}
	}
	if err := shm.Detach(seg); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(ctx); err != nil {
		t.Fatal(err)
	}
}

func mustID(t testing.TB, c *Conn) uint32 {
	id, err := c.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// tempShmFile makes an unlinked file of size bytes, in /dev/shm when present.
func tempShmFile(t testing.TB, size int) *os.File {
	dir := "/dev/shm"
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = t.TempDir()
	}
	f, err := os.OpenFile(filepath.Join(dir, "x11test-"+filepath.Base(t.TempDir())), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(f.Name())
	if err := f.Truncate(int64(size)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestBigRequestPutImage(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	// 400x400 at 4 bytes is 640000 bytes, over the 262140 a plain request can carry.
	const w, h = 400, 400
	data := make([]byte, w*h*4)
	for i := range data {
		if i%4 != 3 {
			data[i] = byte(i * 7)
		}
	}
	pm, _ := c.NewPixmapID()
	root := c.Setup().Screens[0].Root
	if err := c.CreatePixmap(pm, 24, root.Drawable(), w, h); err != nil {
		t.Fatal(err)
	}
	gc, _ := c.NewGCID()
	if err := c.CreateGC(gc, pm.Drawable(), GCValues{}); err != nil {
		t.Fatal(err)
	}
	if err := c.PutImage(ImageZPixmap, pm.Drawable(), gc, w, h, 0, 0, 0, 24, data); err != nil {
		t.Fatal(err)
	}
	img, err := c.GetImage(ctx, ImageZPixmap, pm.Drawable(), 0, 0, w, h, 0xffffffff)
	if err != nil || !bytes.Equal(img.Data, data) {
		t.Fatalf("big image round trip: err=%v len=%d", err, len(img.Data))
	}
	// Beyond the server's limit the call fails locally with a value.
	huge := make([]byte, c.MaxRequestBytes()+8)
	if err := c.PutImage(ImageZPixmap, pm.Drawable(), gc, 1, 1, 0, 0, 0, 24, huge); !errors.Is(err, ErrRequestTooLarge) {
		t.Fatalf("oversize PutImage = %v", err)
	}
}

func TestRandR(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	rr, err := InitRandR(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if rr.Major != 1 || rr.Minor < 3 {
		t.Fatalf("RandR %d.%d", rr.Major, rr.Minor)
	}
	root := c.Setup().Screens[0].Root
	if err := rr.SelectInput(root, RRScreenChangeNotifyMask|RRCrtcChangeNotifyMask|RROutputChangeNotifyMask); err != nil {
		t.Fatal(err)
	}
	res, err := rr.GetScreenResources(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outputs) == 0 || len(res.Crtcs) == 0 || len(res.Modes) == 0 {
		t.Fatalf("resources = %+v", res)
	}
	var found bool
	for _, m := range res.Modes {
		if m.Width == 800 && m.Height == 600 && m.Name != "" {
			found = true
		}
	}
	if !found {
		t.Errorf("no 800x600 mode in %+v", res.Modes)
	}
	oi, err := rr.GetOutputInfo(ctx, res.Outputs[0], res.ConfigTimestamp)
	if err != nil || oi.Name == "" || oi.Connection != RRConnected {
		t.Fatalf("output = %+v, %v", oi, err)
	}
	ci, err := rr.GetCrtcInfo(ctx, oi.Crtc, res.ConfigTimestamp)
	if err != nil || ci.Width != 800 || ci.Height != 600 {
		t.Fatalf("crtc = %+v, %v", ci, err)
	}
	tr, err := rr.GetCrtcTransform(ctx, oi.Crtc)
	if err != nil {
		t.Fatal(err)
	}
	if sx, sy := tr.Current.Scale(); sx != 1 || sy != 1 {
		t.Errorf("transform scale = %v,%v, want identity (%v)", sx, sy, tr.Current)
	}
	if rr.Minor >= 5 {
		mons, err := rr.GetMonitors(ctx, root, true)
		if err != nil || len(mons) == 0 || mons[0].Width != 800 {
			t.Fatalf("monitors = %+v, %v", mons, err)
		}
	}
	if _, err := rr.GetScreenSizeRange(ctx, root); err != nil {
		t.Fatal(err)
	}
	if _, err := rr.GetOutputPrimary(ctx, root); err != nil {
		t.Fatal(err)
	}
}

func TestXInput2VersionSelectAndEvents(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	xi, err := InitXInput2(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if xi.Major != 2 {
		t.Fatalf("XI %d.%d", xi.Major, xi.Minor)
	}
	devs, err := xi.QueryDevice(ctx, XIAllDevices)
	if err != nil || len(devs) < 2 {
		t.Fatalf("devices = %+v, %v", devs, err)
	}
	var sawMasterPointer bool
	for _, d := range devs {
		if d.Use == XIMasterPointer {
			sawMasterPointer = true
			var vals int
			for _, cl := range d.Classes {
				if _, ok := cl.(*XIValuatorClass); ok {
					vals++
				}
			}
			if vals < 2 {
				t.Errorf("master pointer %q has %d valuators", d.Name, vals)
			}
		}
	}
	if !sawMasterPointer {
		t.Error("no master pointer")
	}
	root := c.Setup().Screens[0].Root
	err = xi.SelectEvents(root, XIEventMask{XIAllMasterDevices, XIMask(XIMotion, XIButtonPress, XIKeyPress)},
		XIEventMask{XIAllDevices, XIMask(XIRawMotion, XIRawButtonPress, XIHierarchyChanged)})
	if err != nil {
		t.Fatal(err)
	}
	sel, err := xi.GetSelectedEvents(ctx, root)
	got := map[uint16]uint32{}
	for _, m := range sel {
		got[m.Device] = m.Mask
	}
	if err != nil || len(got) != 2 || got[XIAllMasterDevices] != XIMask(XIMotion, XIButtonPress, XIKeyPress) ||
		got[XIAllDevices] != XIMask(XIRawMotion, XIRawButtonPress, XIHierarchyChanged) {
		t.Fatalf("selected = %+v, %v", sel, err)
	}
	xtestFakeInput(t, c, 6, 0, 123, 77)
	// Raw and device events for one motion arrive in server order; take both.
	var ev *XIDeviceEvent
	var raw *XIRawEvent
	nctx, ncancel := context.WithTimeout(ctx, 5*time.Second)
	defer ncancel()
	for ev == nil || raw == nil {
		e, err := c.Next(nctx)
		if err != nil {
			t.Fatalf("waiting for motion (device %v, raw %v): %v", ev != nil, raw != nil, err)
		}
		switch e := e.(type) {
		case *XIDeviceEvent:
			if e.Type == XIMotion {
				ev = e
			}
		case *XIRawEvent:
			if e.Type == XIRawMotion {
				raw = e
			}
		}
	}
	if ev.RootX != 123 || ev.RootY != 77 {
		t.Errorf("XI motion at %v,%v, want 123,77", ev.RootX, ev.RootY)
	}
	if len(raw.Valuators) == 0 || len(raw.RawValues) != len(raw.Valuators) {
		t.Errorf("raw motion = %+v", raw)
	}
	ps, err := xi.QueryPointer(ctx, root, 2)
	if err != nil || ps.RootX != 123 || ps.RootY != 77 {
		t.Fatalf("XIQueryPointer = %+v, %v", ps, err)
	}
	xtestFakeInput(t, c, 4, 1, 0, 0) // button press
	bp := waitEvent(t, c, func(e *XIDeviceEvent) bool { return e.Type == XIButtonPress })
	if bp.Detail != 1 {
		t.Errorf("button = %d", bp.Detail)
	}
}

func TestXKBMapStateAndEvents(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	xk, err := InitXKB(ctx, c)
	if err != nil {
		t.Skipf("XKB: %v", err)
	}
	flags, err := xk.PerClientFlags(ctx, XKBUseCoreKbd, XKBDetectableAutoRepeat, XKBDetectableAutoRepeat)
	if err != nil || flags.Value&XKBDetectableAutoRepeat == 0 {
		t.Fatalf("PerClientFlags = %+v, %v", flags, err)
	}
	m, err := xk.GetMap(ctx, XKBGetMapParams{Device: XKBUseCoreKbd, Full: XKBAllClientInfo})
	if err != nil {
		t.Fatal(err)
	}
	set := c.Setup()
	if m.MinKeyCode != set.MinKeycode || m.MaxKeyCode != set.MaxKeycode || m.Present&XKBKeySymsMask == 0 ||
		m.TotalSyms == 0 || len(m.Raw) <= 40 {
		t.Fatalf("map header = %+v (raw %d bytes)", m, len(m.Raw))
	}
	t.Logf("XKB GetMap: keycodes %d..%d, %d key types, %d symbols, %d reply bytes", m.MinKeyCode, m.MaxKeyCode, m.TotalTypes, m.TotalSyms, len(m.Raw))

	// StateNotify narrowed to modifier changes.
	err = xk.SelectEvents(XKBUseCoreKbd, XKBStateNotifyMask|XKBNewKeyboardNotifyMask, 0, XKBNewKeyboardNotifyMask, 0, 0,
		map[int]XKBDetail{2: {Affect: uint32(XKBModifierStateMask), Value: uint32(XKBModifierStateMask)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ev, ok := c.Poll(); ok {
		t.Fatalf("SelectEvents with details failed: %v", ev)
	}
	st0, err := xk.GetState(ctx, XKBUseCoreKbd)
	if err != nil || st0.Mods != 0 {
		t.Fatalf("state = %+v, %v", st0, err)
	}
	// Left Shift is keycode 50 on the evdev keymap Xvfb loads.
	xtestFakeInput(t, c, 2, 50, 0, 0)
	ev := waitEvent(t, c, func(e *XKBStateNotifyEvent) bool { return e.Mods&1 != 0 })
	if ev.Changed&XKBModifierStateMask == 0 || ev.BaseMods&1 == 0 {
		t.Errorf("StateNotify = %+v", ev)
	}
	st, err := xk.GetState(ctx, XKBUseCoreKbd)
	if err != nil || st.Mods&1 == 0 {
		t.Fatalf("state after Shift = %+v, %v", st, err)
	}
	xtestFakeInput(t, c, 3, 50, 0, 0)
}

func TestXFixesSelectionOwnerNotify(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	xf, err := InitXFixes(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	root := c.Setup().Screens[0].Root
	clip, _ := c.InternAtom(ctx, "CLIPBOARD", false)
	win, _ := c.NewWindowID()
	if err := c.CreateWindow(win, CreateWindowParams{Parent: root, Width: 10, Height: 10}); err != nil {
		t.Fatal(err)
	}
	if err := xf.SelectSelectionInput(root, clip, XFixesSetSelectionOwnerNotifyMask); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSelectionOwner(win, clip, CurrentTime); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, c, func(e *XFixesSelectionNotifyEvent) bool { return e.Selection == clip })
	if ev.Owner != win {
		t.Errorf("owner = %#x, want %#x", ev.Owner, win)
	}
	o, err := c.GetSelectionOwner(ctx, clip)
	if err != nil || o != win {
		t.Fatalf("owner = %v, %v", o, err)
	}
	rid, _ := c.NewID()
	if err := xf.CreateRegion(Region(rid), Rectangle{0, 0, 5, 5}); err != nil {
		t.Fatal(err)
	}
	if err := xf.SetWindowShapeRegion(win, ShapeInput, 0, 0, Region(rid)); err != nil {
		t.Fatal(err)
	}
	if err := xf.DestroyRegion(Region(rid)); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if ev, ok := c.Poll(); ok {
		t.Fatalf("unexpected %#v", ev)
	}
}

func TestPresentPixmapComplete(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	ctx := testCtx(t)
	pr, err := InitPresent(ctx, c)
	if err != nil {
		t.Skipf("Present: %v", err)
	}
	root := c.Setup().Screens[0].Root
	win, _ := c.NewWindowID()
	if err := c.CreateWindow(win, CreateWindowParams{Parent: root, Width: 64, Height: 64}); err != nil {
		t.Fatal(err)
	}
	c.MapWindow(win)
	eid := mustID(t, c)
	if err := pr.SelectInput(eid, win, PresentCompleteNotifyMask|PresentIdleNotifyMask); err != nil {
		t.Fatal(err)
	}
	pm, _ := c.NewPixmapID()
	c.CreatePixmap(pm, 24, root.Drawable(), 64, 64)
	if err := pr.Pixmap(PresentPixmapParams{Window: win, Pixmap: pm, Serial: 7, Options: PresentOptionCopy}); err != nil {
		t.Fatal(err)
	}
	done := waitEvent(t, c, func(e *PresentCompleteNotifyEvent) bool { return e.Serial == 7 })
	if done.Window != win || done.EventID != eid || done.Kind != PresentCompleteKindPixmap {
		t.Errorf("complete = %+v", done)
	}
	if _, err := pr.QueryCapabilities(ctx, uint32(win)); err != nil {
		t.Fatal(err)
	}
}

func TestQuitsCleanlyAndReportsClose(t *testing.T) {
	s := startXvfb(t)
	c := dialTest(t, s)
	c.Close()
	if _, err := c.Next(testCtx(t)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Next after Close = %v", err)
	}
	if err := c.MapWindow(1); !errors.Is(err, ErrClosed) {
		t.Fatalf("send after Close = %v", err)
	}
	select {
	case <-c.Done():
	case <-time.After(time.Second):
		t.Fatal("Done not closed")
	}
}
