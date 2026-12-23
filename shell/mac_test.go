//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"errors"
	"image"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/capture"
	"recursiveai.org/go/oneplatform/event"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/menu"
	"recursiveai.org/go/oneplatform/placement"
	"recursiveai.org/go/oneplatform/sysinput"
)

// AppKit belongs to the first thread: TestMain keeps the main goroutine there,
// running submitted functions and the run loop.
var mainWork = make(chan func())

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	live := os.Getenv("ONEPLATFORM_LIVE_DESKTOP") == "1" && ns.Load() == nil
	done := make(chan int)
	go func() { done <- m.Run() }()
	for {
		select {
		case f := <-mainWork:
			f()
		case code := <-done:
			os.Exit(code)
		default:
			if live {
				turnLoop()
			} else {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
}

func onMainThread(f func()) {
	done := make(chan struct{})
	mainWork <- func() { defer close(done); f() }
	<-done
}

func startMac(t *testing.T) *macDesktop {
	if os.Getenv("ONEPLATFORM_LIVE_DESKTOP") != "1" {
		t.Skip("puts items on the screen; set ONEPLATFORM_LIVE_DESKTOP=1")
	}
	d, err := openMac()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		panic("unreachable")
	}
}

func TestMacTray(t *testing.T) {
	d := startMac(t)
	items := []menu.Item{{ID: "run", Label: "Run", Shortcut: "Ctrl+R"}, {Kind: menu.Separator}, {ID: "off", Label: "Off", Disabled: true},
		{Label: "More", Children: []menu.Item{{ID: "deep", Label: "Deep"}}}}
	icon := image.NewNRGBA(image.Rect(0, 0, 36, 36))
	for i := 3; i < len(icon.Pix); i += 4 {
		icon.Pix[i] = 255
	}
	tray, err := d.NewTray(context.Background(), TrayOptions{Title: "OPTest", Icons: []image.Image{icon}, Menu: items, Tooltip: Tooltip{Title: "tip"}})
	if err != nil {
		t.Fatal(err)
	}
	if !tray.Choose("Run") || receive(t, tray.Events()).ItemID != "run" {
		t.Error("tray item")
	}
	time.Sleep(300 * time.Millisecond)
	if r, ok := tray.Bounds(); !ok || r.Dx() < statusIconSize || r.Dy() <= 0 {
		t.Errorf("bounds %v %v", r, ok)
	}
	tray.Update(TrayOptions{Title: "OPTest2"})
	tray.SetMenu(nil)
	if tray.Choose("Run") {
		t.Error("chose from a menu that was removed")
	}
	// Without a menu a click activates.
	onMainThread(func() { ns.Pool(func() { ns.Send(ns.Send(tray.item, "button"), "performClick:", 0) }) })
	if e := receive(t, tray.Events()); e.Kind != TrayEventActivate {
		t.Errorf("click: %+v", e)
	}
	if err := tray.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := <-tray.Events(); ok {
		t.Error("events still open")
	}
}

// TestMacOpen covers the portable Desktop over AppKit.
func TestMacOpen(t *testing.T) {
	startMac(t) // skips without a window server
	ctx := context.Background()
	d, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, ok := d.native.(macNative); !ok {
		t.Fatal("Open did not use AppKit")
	}
	tray, err := d.NewTray(ctx, TrayOptions{Title: "OPTest", Menu: []menu.Item{{ID: "a", Label: "A && B"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !tray.Choose("A && B") || receive(t, tray.Events()).ItemID != "a" {
		t.Error("tray item with a literal ampersand")
	}
	if err := d.RevealPath(ctx, "/no/such/file"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("reveal of a missing file: %v", err)
	}
	s, err := d.NewShortcutSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Bind(ctx, []Shortcut{{ID: "open-test", Trigger: "CTRL+ALT+SHIFT+F19"}}); err != nil {
		t.Fatal(err)
	}
	if !d.PressShortcut("open-test") || receive(t, s.Events()).ID != "open-test" {
		t.Error("pressed shortcut")
	}
	if err := s.Close(); err != nil || d.PressShortcut("open-test") {
		t.Errorf("hotkey still bound after its session closed: %v", err)
	}
}

func TestMacPopUpMenuEndsWithContext(t *testing.T) {
	d := startMac(t)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	start := time.Now()
	id, err := d.PopUpMenu(ctx, placement.Point{X: 80, Y: 80}, []menu.Item{{ID: "a", Label: "A"}})
	if !errors.Is(err, context.DeadlineExceeded) || id != "" || time.Since(start) < 600*time.Millisecond {
		t.Errorf("PopUpMenu = %q, %v after %v", id, err, time.Since(start))
	}
}

func TestMacHotkey(t *testing.T) {
	d := startMac(t)
	ctx := context.Background()
	if _, err := d.BindShortcuts(ctx, []Shortcut{{ID: "bad", Trigger: "CTRL+Nonsense"}}); !errors.Is(err, ErrUnavailable) || !errors.Is(err, ErrInvalidShortcut) {
		t.Errorf("unknown key: %v", err)
	}
	bound, err := d.BindShortcuts(ctx, []Shortcut{{ID: "one", Trigger: "CTRL+ALT+SHIFT+F11"}})
	if err != nil || len(bound) != 1 {
		t.Fatal(bound, err)
	}
	// The same chord again is refused and releases nothing bound earlier.
	_, err = d.BindShortcuts(ctx, []Shortcut{{ID: "two", Trigger: "CTRL+ALT+SHIFT+F11"}})
	var ue *UnavailableError
	if !errors.As(err, &ue) {
		t.Errorf("taken chord: %v", err)
	}
	if d.PressShortcut("nope") || !d.PressShortcut("one") {
		t.Error("PressShortcut")
	}
	if e := receive(t, d.ShortcutEvents()); e.ID != "one" || !e.Pressed {
		t.Errorf("event %+v", e)
	}
	d.UnbindShortcuts()
	if d.PressShortcut("one") {
		t.Error("pressed after unbinding")
	}
}

func TestMacPanels(t *testing.T) {
	d := startMac(t)
	// From another goroutine, ended by code.
	result := make(chan error, 1)
	go func() {
		_, err := d.OpenFile(context.Background(), FileDialog{Title: "Pick", Filters: []FileFilter{{Globs: []string{"*.txt"}, MIMETypes: []string{"image/png"}}}})
		result <- err
	}()
	for i := 0; !d.PanelOpen() && i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	_, err := d.OpenFolder(context.Background(), FileDialog{})
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("second panel: %v", err)
	}
	if !d.EndPanel(false) {
		t.Error("no panel to end")
	}
	if err := receive(t, result); !errors.Is(err, ErrCanceled) {
		t.Errorf("ended panel: %v", err)
	}
	// Blocking the main thread, ended by its context.
	onMainThread(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := d.SaveFile(ctx, FileDialog{FileName: "a.txt"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("SaveFile = %v", err)
		}
	})
	if d.PanelOpen() || d.EndPanel(false) {
		t.Error("a panel is left open")
	}
	if _, err := d.OpenFile(context.Background(), FileDialog{Filters: []FileFilter{{Globs: []string{"a*"}}}}); !errors.Is(err, ErrInvalidFilter) {
		t.Errorf("bad glob: %v", err)
	}
}

func TestMacNotifyNeedsBundle(t *testing.T) {
	d := startMac(t)
	err := d.Notify(context.Background(), Notification{ID: "n", Title: "t"})
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("Notify outside a bundle: %v", err)
	}
	if err := d.OpenURL(context.Background(), "file:///etc/hosts"); !errors.Is(err, ErrInvalidURL) {
		t.Errorf("OpenURL(file): %v", err)
	}
}

// ours reports whether what is posted now lands in this process: keys go to
// the application in front, a click to the window under the point. A test must
// never type or click into another program on someone's desktop.
func ours(click *image.Point) bool {
	ok := false
	onMainThread(func() {
		ns.Pool(func() {
			front := ns.Send(ns.Send(ns.Class("NSWorkspace"), "sharedWorkspace"), "frontmostApplication")
			if front == 0 || int32(ns.Send(front, "processIdentifier")) != int32(os.Getpid()) {
				return
			}
			if click == nil {
				ok = true
				return
			}
			h := ns.GetRect(ns.Send(ns.Send(ns.Class("NSScreen"), "screens"), "objectAtIndex:", 0), "frame").H
			n := ns.SendF(ns.Class("NSWindow"), "windowNumberAtPoint:belowWindowWithWindowNumber:", []uintptr{0},
				float64(click.X), h-float64(click.Y))
			app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
			ok = n != 0 && ns.Send(app, "windowWithWindowNumber:", n) != 0
		})
	})
	return ok
}

// The window is filled, captured and typed into; only its own pixels are read.
func TestMacScreenshotAndInput(t *testing.T) {
	d := startMac(t)
	var (
		app    *oneplatform.App
		win    *oneplatform.Window
		menuID string
		typed  strings.Builder
		err    error
		front  bool
	)
	pump := func(span time.Duration) {
		onMainThread(func() {
			for end := time.Now().Add(span); time.Now().Before(end); {
				{
					wctx, cancel := context.WithTimeout(context.Background(), time.Until(end))
					_ = app.Wait(wctx)
					cancel()
				}
				for ev, ok := app.Next(); ok; ev, ok = app.Next() {
					switch e := ev.(type) {
					case event.MenuChosen:
						menuID = e.ID
					case event.Text:
						typed.WriteString(e.Text)
					case event.Focus:
						front = e.Focused
					}
				}
			}
		})
	}
	onMainThread(func() {
		if app, err = oneplatform.New(); err != nil {
			return
		}
		if win, err = app.NewWindow(oneplatform.WithTitle("OPShot"), oneplatform.WithPixelSize(300, 200)); err != nil {
			return
		}
		err = win.MoveTo(60, 60)
	})
	if app == nil || err != nil {
		t.Fatal(err)
	}
	defer onMainThread(func() { app.Close() })
	pump(500 * time.Millisecond)
	var x, y int
	onMainThread(func() {
		x, y = win.Position()
		// Blue 0, green 0, red 255.
		pix := make([]byte, 600*400*4)
		for i := 0; i < len(pix); i += 4 {
			pix[i+2], pix[i+3] = 255, 255
		}
		err = win.Present(oneplatform.Frame{Pix: pix, Width: 600, Height: 400, Stride: 2400})
		_ = win.SetMenuBar([]menu.Menu{{Title: "&Win", Items: []menu.Item{{ID: "w", Label: "&Own", Shortcut: "Ctrl+M"}}}})
	})
	if err != nil {
		t.Fatal(err)
	}
	pump(700 * time.Millisecond)

	grab, err := capture.CaptureRect(context.Background(), image.Rect(x+100, y+100, x+150, y+130))
	if err != nil {
		t.Fatal(err)
	}
	shot := grab.Image()
	c := shot.NRGBAAt(shot.Rect.Dx()/2, shot.Rect.Dy()/2)
	if c.R < 200 || c.G > 60 || c.B > 60 || shot.Rect.Dx() < 50 {
		// Without our window there, the click and keys would go elsewhere.
		t.Fatalf("captured %v, %v", shot.Rect, c)
	}

	in, err := sysinput.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	ctx := context.Background()
	// post sends one input only while it cannot reach another program.
	post := func(at *image.Point, send func() error) {
		t.Helper()
		if !ours(at) {
			t.Fatal("another program is in front or under the pointer: no input was sent")
		}
		if err := send(); err != nil {
			t.Fatal(err)
		}
		pump(200 * time.Millisecond)
	}
	at := image.Pt(x+120, y+120)
	// The pointer first, then the button, each checked on its own.
	post(&at, func() error { return in.MoveTo(ctx, at.X, at.Y) })
	post(&at, func() error { return in.Click(ctx, event.ButtonLeft) })
	if !front {
		t.Fatal("the window does not have the keyboard: not typing")
	}
	for _, r := range "hé€" {
		post(nil, func() error { return in.TypeText(ctx, string(r)) })
	}
	// A menu shortcut matches the character, and keys are named by US
	// position: M is where most layouts keep it.
	held := false
	// Command never stays down: if a check below fails while it is held, the
	// release goes out whatever is in front.
	defer func() {
		if held {
			if err := in.Key(ctx, keys.KeyLeftMeta, false); err != nil {
				t.Error(err)
			}
		}
	}()
	post(nil, func() error {
		held = true
		return in.Key(ctx, keys.KeyLeftMeta, true)
	})
	post(nil, func() error { return in.KeyPress(ctx, keys.KeyM) })
	post(nil, func() error {
		err := in.Key(ctx, keys.KeyLeftMeta, false)
		held = err != nil
		return err
	})
	if typed.String() != "hé€" {
		t.Errorf("typed %q", typed.String())
	}
	if menuID != "w" {
		t.Errorf("the window's menu shortcut chose %q", menuID)
	}
	if !d.ChooseMenuBarItem("Win", "Own") {
		t.Error("the window's menu is not on the bar")
	}
}

func TestMacAutostart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	a := Autostart{ID: "org.example.Kit", Exec: `"/Applications/My App" --a "<&>"`}
	if err := EnableAutostart(a); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library", "LaunchAgents", "org.example.Kit.plist")
	out, err := exec.Command("/usr/bin/plutil", "-extract", "ProgramArguments", "json", "-o", "-", path).CombinedOutput()
	if err != nil || strings.ReplaceAll(string(out), `\/`, "/") != `["/Applications/My App","--a","<&>"]` {
		t.Errorf("plist arguments %s %v", out, err)
	}
	if on, err := AutostartEnabled(a.ID); !on || err != nil {
		t.Error(on, err)
	}
	if err := DisableAutostart(a.ID); err != nil {
		t.Fatal(err)
	}
	if on, _ := AutostartEnabled(a.ID); on {
		t.Error("still enabled")
	}
	if err := EnableAutostart(Autostart{ID: "../x", Exec: "a"}); !errors.Is(err, ErrInvalidID) {
		t.Error(err)
	}
}

// The application delegate receives what the system asks to open.
func TestMacOpenEvents(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LIVE_DESKTOP") != "1" {
		t.Skip("starts the application object; set ONEPLATFORM_LIVE_DESKTOP=1")
	}
	var app *oneplatform.App
	var err error
	onMainThread(func() { app, err = oneplatform.New() })
	if err != nil {
		t.Fatal(err)
	}
	defer onMainThread(func() { app.Close() })
	send := func(address string) {
		onMainThread(func() {
			ns.Pool(func() {
				shared := ns.Send(ns.Class("NSApplication"), "sharedApplication")
				u := ns.Send(ns.Class("NSURL"), "URLWithString:", ns.String(address))
				ns.Send(ns.Send(shared, "delegate"), "application:openURLs:", shared, ns.Array(u))
			})
		})
	}
	// One that arrives before anyone asks is kept.
	send("myapp://early")
	d := startMac(t)
	if a := receive(t, d.OpenEvents()); a.Kind != OpenRequest || len(a.URIs) != 1 || a.URIs[0] != "myapp://early" {
		t.Errorf("early: %+v", a)
	}
	send("file:///tmp/a.txt")
	if a := receive(t, d.OpenEvents()); len(a.URIs) != 1 || a.URIs[0] != "file:///tmp/a.txt" {
		t.Errorf("later: %+v", a)
	}
}

// Registers the test program as a login item and removes it again, from a
// bundle made for the test: TestMacLoginItem runs this binary inside it.
func TestMacLoginItemInBundle(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LOGIN_ITEM") != "1" {
		t.Skip("run by TestMacLoginItem")
	}
	a := Autostart{ID: "org.recursiveai.oneplatform.logintest", Exec: "unused"}
	if on, err := AutostartEnabled(a.ID); on || err != nil {
		t.Fatalf("before: %v %v", on, err)
	}
	if err := EnableAutostart(a); err != nil {
		t.Fatal(err)
	}
	on, err := AutostartEnabled(a.ID)
	t.Log("enabled after registering:", on, err)
	if err := DisableAutostart(a.ID); err != nil {
		t.Fatal(err)
	}
	if on, err := AutostartEnabled(a.ID); on || err != nil {
		t.Errorf("after: %v %v", on, err)
	}
}

func TestMacLoginItem(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LOGIN_ITEM_TEST") != "1" {
		t.Skip("adds and removes a login item; set ONEPLATFORM_LOGIN_ITEM_TEST=1")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "LoginTest.app", "Contents")
	if err := os.MkdirAll(filepath.Join(dir, "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.recursiveai.oneplatform.logintest</string><key>CFBundleExecutable</key><string>test</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>`
	if err := errors.Join(os.WriteFile(filepath.Join(dir, "MacOS", "test"), bin, 0o755), os.WriteFile(filepath.Join(dir, "Info.plist"), []byte(plist), 0o644)); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", filepath.Dir(dir)).CombinedOutput(); err != nil {
		t.Fatalf("codesign: %s", out)
	}
	cmd := exec.Command(filepath.Join(dir, "MacOS", "test"), "-test.v", "-test.run", "^TestMacLoginItemInBundle$", "-test.timeout", "30s")
	cmd.Env = append(os.Environ(), "ONEPLATFORM_LOGIN_ITEM=1")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Error(err)
	}
}

// The recent documents are AppKit's, on the main thread: a call from another
// goroutine is carried there while the run loop turns, and returns in time.
// The list cleared is this test program's own.
func TestMacRecentDocuments(t *testing.T) {
	if os.Getenv("ONEPLATFORM_LIVE_DESKTOP") != "1" {
		t.Skip("changes the desktop's recent items; set ONEPLATFORM_LIVE_DESKTOP=1")
	}
	count := func() (n int) {
		onMainThread(func() {
			ns.Pool(func() {
				c := ns.ID(ns.Send(ns.Class("NSDocumentController"), "sharedDocumentController"))
				n = int(ns.Send(ns.ID(ns.Send(c, "recentDocumentURLs")), "count"))
			})
		})
		return n
	}
	path := filepath.Join(t.TempDir(), "recent.txt")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AddRecentDocument(path, "", ""); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d recent after adding", count())
	if err := ClearRecentDocuments(""); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Errorf("%d recent after clearing", n)
	}
	// And from the main thread itself, as a program's UI goroutine calls it.
	onMainThread(func() {
		if err := AddRecentDocument(path, "", ""); err != nil {
			t.Error(err)
		}
		if err := ClearRecentDocuments(""); err != nil {
			t.Error(err)
		}
	})
}
