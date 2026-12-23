//go:build windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"runtime"
	"sync"
	"time"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// printDPI caps the resolution pages are drawn at: a whole sheet at 600 dots
// to the inch is over a hundred megabytes.
const printDPI = 300

// maxPrintPixels bounds the picture of one page.
const maxPrintPixels = 1 << 26

type windowsJob struct {
	title    string
	settings PrintSettings
	dc       *w32.PrintDC
}

func printChoice(s PrintSettings) w32.PrintChoice {
	c := w32.PrintChoice{Printer: s.Printer, Copies: s.Copies, Collate: s.Collate, Landscape: s.Landscape,
		Monochrome: s.Monochrome, Width: s.PaperWidth, Height: s.PaperHeight}
	for _, r := range s.Pages {
		c.Ranges = append(c.Ranges, [2]int{r.From, r.To})
	}
	return c
}

func printSettings(c w32.PrintChoice) PrintSettings {
	s := PrintSettings{Printer: c.Printer, Copies: c.Copies, Collate: c.Collate, Landscape: c.Landscape,
		Monochrome: c.Monochrome, PaperWidth: c.Width, PaperHeight: c.Height}
	for _, r := range c.Ranges {
		s.Pages = append(s.Pages, PageRange{r[0], r[1]})
	}
	return s
}

// printDialogCloses is how long a dialog is given to close once the context
// has ended, before the call returns without it.
const printDialogCloses = 2 * time.Second

// modal keeps the caller's window from taking input while the print dialog is
// open. The dialog is never owned by that window: the one Windows 11 shows is
// drawn by another process and cannot be closed from here, so what it disables
// could not be given back. The library disables the window itself instead, and
// can always enable it again.
type modal struct {
	mu     sync.Mutex
	window uintptr // 0 for none
	// held is set while the window is disabled by us; over once it may no
	// longer be.
	held, over bool
}

// hold disables the window, whose thread must be taking its messages.
func (m *modal) hold() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.window != 0 && !m.over && !m.held {
		// A window already disabled is someone else's to enable.
		m.held = !w32.EnableWindow(m.window, false)
	}
}

// release gives the window back, for good, and reports whether it was held.
func (m *modal) release() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	held := m.held
	if held {
		w32.EnableWindow(m.window, true)
	}
	m.held, m.over = false, true
	return held
}

// standIn makes the window the dialog is owned by, on the calling thread. It
// is never shown. Where there is a parent it lies over it, so that the dialog
// is placed and stacked as the parent's.
func standIn(parent uintptr, title string) (uintptr, error) {
	var at w32.Rect
	if parent != 0 {
		at, _ = w32.GetWindowRect(parent)
	}
	return w32.CreateWindowEx(0, &w32.UTF16("STATIC")[0], &w32.UTF16(title)[0], w32.WS_POPUP,
		at.Left, at.Top, int32(at.W()), int32(at.H()), parent, 0, 0)
}

// printDialog shows the common print dialog (PrintDlgExW) on a thread of its
// own, in the single-threaded apartment it needs. The parent window must be
// taking its messages meanwhile.
func (d *winDesktop) printDialog(ctx context.Context, dialog PrintDialog) (printJobber, PrintSettings, error) {
	if err := d.live(); err != nil {
		return nil, PrintSettings{}, err
	}
	type answer struct {
		dc     *w32.PrintDC
		choice w32.PrintChoice
		err    error
	}
	out := make(chan answer, 1)
	tid := make(chan uint32, 1)
	parent := &modal{window: parentHWND(parentString(dialog.Parent))}
	go func() {
		// The thread ends with the goroutine.
		runtime.LockOSThread()
		tid <- w32.CurrentThreadID()
		if h := w32.CoInitialize(false); h.Failed() {
			out <- answer{err: h}
			return
		}
		defer w32.CoUninitialize()
		owner, err := standIn(parent.window, dialog.Title)
		if err != nil {
			out <- answer{err: err}
			return
		}
		defer w32.DestroyWindow(owner)
		pages := dialog.Pages
		if pages == 0 {
			pages = 9999 // not laid out yet
		}
		parent.hold()
		if err := ctx.Err(); err != nil {
			parent.release()
			out <- answer{err: err}
			return
		}
		dc, choice, err := w32.ShowPrintDialog(owner, printChoice(dialog.Settings), pages)
		// Enabled before the stand-in goes, so the focus has somewhere to go.
		if parent.release() {
			w32.SetForegroundWindow(parent.window)
		}
		out <- answer{dc, choice, err}
	}()
	thread := <-tid
	var a answer
	select {
	case a = <-out:
	case <-ctx.Done():
		parent.release()
		// The dialog of Windows 10 is a window of this thread and closes, also
		// one that is only now appearing. Windows documents no way to close
		// the Windows 11 one: it is left to the person, and what it answers
		// is dropped.
		discard := func(a answer) {
			if a.dc != nil {
				a.dc.Close()
			}
		}
		for limit := time.After(printDialogCloses); ; {
			w32.EnumThreadWindows(thread, func(h uintptr) bool {
				if w32.ClassName(h) == "#32770" { // the dialog box class
					w32.PostMessage(h, w32.WM_CLOSE, 0, 0)
				}
				return true
			})
			select {
			case a = <-out:
				discard(a)
			case <-limit:
				go func() { discard(<-out) }()
			case <-time.After(100 * time.Millisecond):
				continue
			}
			return nil, PrintSettings{}, ctx.Err()
		}
	}
	if a.err != nil {
		return nil, PrintSettings{}, printError(a.err)
	}
	job := &windowsJob{title: dialog.Title, settings: printSettings(a.choice), dc: a.dc}
	return job, job.settings, nil
}

func (d *winDesktop) openPrinter(_ context.Context, s PrintSettings) (printJobber, PrintSettings, error) {
	if err := d.live(); err != nil {
		return nil, PrintSettings{}, err
	}
	dc, choice, err := w32.OpenPrintDC(printChoice(s))
	if err != nil {
		return nil, PrintSettings{}, printError(err)
	}
	job := &windowsJob{settings: printSettings(choice), dc: dc}
	return job, job.settings, nil
}

func printError(err error) error {
	switch {
	case errors.Is(err, w32.ErrPrintCancelled):
		return ErrCanceled
	case errors.Is(err, w32.ErrNoPrinter):
		return fmt.Errorf("%w: %v", ErrPrintSettings, err)
	}
	return fmt.Errorf("%w: %v", ErrPrintFailed, err)
}

func (j *windowsJob) close() { j.dc.Close() }

func (j *windowsJob) print(ctx context.Context, doc PrintDocument) (PrintResult, error) {
	if doc.Render == nil || doc.Pages <= 0 {
		return PrintResult{}, fmt.Errorf("%w: Windows prints pictures of the pages: Render and Pages", ErrPrintDocument)
	}
	var pages []int
	if len(j.settings.Pages) == 0 {
		for i := range doc.Pages {
			pages = append(pages, i)
		}
	}
	for _, r := range j.settings.Pages {
		for n := r.From; n <= min(r.To, doc.Pages); n++ {
			pages = append(pages, n-1)
		}
	}
	if len(pages) == 0 {
		return PrintResult{}, fmt.Errorf("%w: no page of the document is in the ranges", ErrPrintSettings)
	}
	sheet := j.dc.Sheet()
	if sheet.Width <= 0 || sheet.Height <= 0 || sheet.DPIX <= 0 || sheet.DPIY <= 0 {
		return PrintResult{}, fmt.Errorf("%w: the printer does not describe its paper", ErrPrintFailed)
	}
	if err := j.dc.Start(j.title, doc.OutputFile); err != nil {
		if errors.Is(err, w32.ErrPrintCancelled) {
			return PrintResult{}, ErrCanceled
		}
		return PrintResult{}, printError(err)
	}
	defer j.dc.Abort()
	for _, i := range pages {
		if err := ctx.Err(); err != nil {
			return PrintResult{}, err
		}
		picture, err := doc.Render(i, float64(min(sheet.DPIX, sheet.DPIY, printDPI)))
		if err != nil {
			return PrintResult{}, fmt.Errorf("%w: page %d: %w", ErrPrintFailed, i+1, err)
		}
		if picture == nil {
			return PrintResult{}, fmt.Errorf("%w: page %d has no picture", ErrPrintDocument, i+1)
		}
		pixels, w, h := paperPixels(picture)
		if pixels == nil {
			return PrintResult{}, fmt.Errorf("%w: page %d is %d by %d", ErrPrintDocument, i+1, w, h)
		}
		// Centred on the sheet and not stretched out of shape.
		dw, dh := sheet.Width, sheet.Width*h/w
		if dh > sheet.Height {
			dw, dh = sheet.Height*w/h, sheet.Height
		}
		if err := j.dc.Page(pixels, w, h, (sheet.Width-dw)/2, (sheet.Height-dh)/2, dw, dh); err != nil {
			return PrintResult{}, printError(err)
		}
	}
	if err := j.dc.End(); err != nil {
		return PrintResult{}, printError(err)
	}
	return PrintResult{Pages: len(pages)}, nil
}

// paperPixels is picture over white as BGRA rows, nil when its size is not
// printable.
func paperPixels(picture image.Image) ([]byte, int, int) {
	b := picture.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 || w*h > maxPrintPixels {
		return nil, w, h
	}
	sheet := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(sheet, sheet.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(sheet, sheet.Rect, picture, b.Min, draw.Over)
	for i := 0; i+3 < len(sheet.Pix); i += 4 {
		sheet.Pix[i], sheet.Pix[i+2] = sheet.Pix[i+2], sheet.Pix[i]
	}
	return sheet.Pix, w, h
}
