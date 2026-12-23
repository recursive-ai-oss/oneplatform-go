//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// blankPDF is a document of empty A4 pages.
func blankPDF(pages int) []byte {
	var b bytes.Buffer
	var offsets []int
	object := func(body string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	b.WriteString("%PDF-1.4\n")
	object("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	object(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", pages, kids))
	for range pages {
		object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] >>")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return b.Bytes()
}

// A save job runs the print operation without a printer or a window.
func TestMacPrintToFile(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PRINT_TO_FILE") != "1" {
		t.Skip("set ONEPLATFORM_PRINT_TO_FILE=1")
	}
	d := startMac(t)
	out := filepath.Join(t.TempDir(), "printed.pdf")
	job, settings, err := d.openPrinter(context.Background(), PrintSettings{Copies: 2, Landscape: true})
	if err != nil {
		t.Fatal(err)
	}
	session := newSession(job, settings)
	defer session.Close()
	t.Logf("%+v", session.Settings())
	if got := session.Settings(); got.Copies != 2 || !got.Landscape || got.PaperWidth <= 0 {
		t.Error("settings", got)
	}
	r, err := session.Print(context.Background(), PrintDocument{PDF: blankPDF(3), OutputFile: out})
	if err != nil || r != (PrintResult{Pages: 3}) {
		t.Fatal(r, err)
	}
	if b, err := os.ReadFile(out); err != nil || !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatal("nothing was saved", err)
	}
	if _, err := session.Print(context.Background(), PrintDocument{PDF: []byte("not a document"), OutputFile: out}); !errors.Is(err, ErrPrintDocument) {
		t.Error(err)
	}
}

// The panel opens and ending the context closes it; nothing is printed.
func TestMacPrintDialogEnds(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PRINT_DIALOG_TEST") != "1" {
		t.Skip("opens the print panel; set ONEPLATFORM_PRINT_DIALOG_TEST=1")
	}
	d := startMac(t)
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		start := time.Now()
		_, _, err := d.printDialog(ctx, PrintDialog{Title: "test", Settings: PrintSettings{Copies: 2}})
		cancel()
		t.Log(err, time.Since(start))
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
			t.Fatal(err)
		}
	}
}

// The panel's Print button, pressed as assistive technology presses it and then
// as a click would, answers the dialog. Nothing is printed, for no session
// prints. macOS disables the button while no printer is set up; the panel is
// then cancelled and the test is skipped.
func TestMacPrintDialogAccepts(t *testing.T) {
	if os.Getenv("ONEPLATFORM_PRINT_DIALOG_TEST") != "1" {
		t.Skip("opens the print panel; set ONEPLATFORM_PRINT_DIALOG_TEST=1")
	}
	d := startMac(t)
	for _, press := range []string{"accessibilityPerformPress", "performClick:"} {
		var p pressed
		done := make(chan struct{})
		go func() {
			defer close(done)
			time.Sleep(3 * time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := macwin.OnMain(ctx, func() { p = pressPrint(t, press) }); err != nil {
				t.Error("the modal loop performed nothing:", err)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		start := time.Now()
		_, settings, err := d.printDialog(ctx, PrintDialog{Title: "test", Settings: PrintSettings{Copies: 2, Landscape: true}})
		cancel()
		<-done
		t.Logf("%s: %v after %v, %+v, %+v", press, err, time.Since(start), settings, p)
		if p.disabled && p.printers == 0 {
			if !errors.Is(err, ErrCanceled) {
				t.Fatal("Cancel did not answer the dialog:", err)
			}
			t.Skip("no printer is set up, so the panel's Print button is disabled")
		}
		if err != nil || settings.Copies != 2 || !settings.Landscape {
			t.Error(press, "did not answer the dialog")
		}
	}
}

// pressed is what pressPrint found.
type pressed struct {
	printers uintptr
	disabled bool
}

// pressPrint logs the buttons of the modal window and presses its Print button,
// or Cancel where Print is disabled. Main thread only.
func pressPrint(t *testing.T, press string) (p pressed) {
	text := func(obj ns.ID, selector string) string {
		s, _ := ns.GoString(ns.Send(obj, selector), 256)
		return s
	}
	app := ns.Send(ns.Class("NSApplication"), "sharedApplication")
	modal := ns.ID(ns.Send(app, "modalWindow"))
	p.printers = ns.Send(ns.Send(ns.Class("NSPrinter"), "printerNames"), "count")
	t.Logf("modal window %q, active %t, printers %d", text(modal, "title"), ns.Bool(app, "isActive"), p.printers)
	buttons := map[string]ns.ID{}
	seen := 0
	var walk func(view ns.ID, depth int)
	walk = func(view ns.ID, depth int) {
		// The panel has several hundred views, its own buttons last.
		if view == 0 || depth > 30 || seen >= 5000 {
			return
		}
		seen++
		if ns.Bool(view, "isKindOfClass:", ns.Class("NSButton")) {
			title := text(view, "title")
			t.Logf("%s %q enabled %t", text(view, "className"), title, ns.Bool(view, "isEnabled"))
			buttons[title] = view
		}
		subviews := ns.Send(view, "subviews")
		for i := range min(ns.Send(subviews, "count"), 200) {
			walk(ns.Send(subviews, "objectAtIndex:", i), depth+1)
		}
	}
	walk(ns.Send(modal, "contentView"), 0)
	t.Log(seen, "views")
	button := buttons["Print"]
	if button == 0 {
		t.Error("no NSButton titled Print")
		return p
	}
	if p.disabled = !ns.Bool(button, "isEnabled"); p.disabled {
		if button = buttons["Cancel"]; button == 0 {
			t.Error("no NSButton titled Cancel")
			return p
		}
	}
	if press == "performClick:" {
		ns.Send(button, press, 0)
	} else {
		t.Log(press, ns.Bool(button, press))
	}
	return p
}
