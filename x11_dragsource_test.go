//go:build linux

package oneplatform_test

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/internal/x11"
)

// Drags from this process onto tools/dragprobe, another program, with the
// pointer moved by XTEST.
func TestX11DragToAnotherProgram(t *testing.T) {
	app := x11App(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	probe := t.TempDir() + "/dragprobe"
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", probe, "./tools/dragprobe").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	target := exec.CommandContext(ctx, probe, "-role", "target", "-timeout", "30s")
	target.Env = append(os.Environ(), "ONEPLATFORM_BACKEND=x11")
	target.Stderr = os.Stderr
	out, err := target.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := target.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		for s := bufio.NewScanner(out); s.Scan(); {
			lines <- s.Text()
		}
		close(lines)
	}()
	line := <-lines
	if !strings.HasPrefix(line, "ready") {
		t.Fatal("target:", line)
	}
	time.Sleep(500 * time.Millisecond)

	w, err := app.NewWindow(oneplatform.WithSize(200, 150))
	if err != nil {
		t.Fatal(err)
	}
	if err := w.FillSolid(0xff2060c0); err != nil {
		t.Fatal(err)
	}
	pumpFor(ctx, app, 300*time.Millisecond)
	c, err := x11.Dial(ctx, os.Getenv("DISPLAY"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	xt, err := x11.InitXTest(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	root := c.Screen(0).Root
	// With no window manager both windows sit at the origin, so ours is moved
	// clear of the target's.
	if err := w.MoveTo(400, 300); err != nil {
		t.Fatal(err)
	}
	pumpFor(ctx, app, 300*time.Millisecond)
	move := func(x, y int16) { x11Move(t, xt, root, x, y) }
	move(450, 350)
	x11Press(t, xt, root, true)
	pumpFor(ctx, app, 200*time.Millisecond)
	if err := w.StartDrag(oneplatform.DragData{Text: "from the test"}, event.DragCopy|event.DragMove); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		move(int16(450-i*20), int16(350-i*13))
		pumpFor(ctx, app, 20*time.Millisecond)
	}
	pumpFor(ctx, app, 500*time.Millisecond)
	x11Press(t, xt, root, false)
	var done *event.DragDone
	for done == nil && ctx.Err() == nil {
		pumpFor(ctx, app, 100*time.Millisecond)
		for ev, ok := app.Next(); ok; ev, ok = app.Next() {
			if d, ok := ev.(event.DragDone); ok {
				done = &d
			}
		}
	}
	if done == nil || done.Action != event.DragCopy {
		t.Fatalf("done %+v", done)
	}
	var got []string
	for l := range lines {
		got = append(got, l)
	}
	if err := target.Wait(); err != nil || !strings.Contains(strings.Join(got, "\n"), `drop "from the test" 0 file(s)`) {
		t.Fatal(err, got)
	}
}

func x11Move(t *testing.T, xt *x11.XTest, root x11.Window, x, y int16) {
	t.Helper()
	if err := xt.FakeInput(x11.FakeMotionNotify, 0, 0, root, x, y); err != nil {
		t.Fatal(err)
	}
}

func x11Press(t *testing.T, xt *x11.XTest, root x11.Window, down bool) {
	t.Helper()
	typ := x11.FakeButtonRelease
	if down {
		typ = x11.FakeButtonPress
	}
	if err := xt.FakeInput(typ, 1, 0, root, 0, 0); err != nil {
		t.Fatal(err)
	}
}

// pumpFor pumps for the whole time: Pump returns at the first event.
func pumpFor(ctx context.Context, app *oneplatform.App, d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end) && ctx.Err() == nil; {
		{
			wctx, cancel := context.WithTimeout(ctx, time.Until(end))
			_ = app.Wait(wctx)
			cancel()
		}
	}
}
