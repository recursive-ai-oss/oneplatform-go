package shell

// Printing is in two steps, as the systems have it: the dialog, which says
// what paper the person chose, and then the job, laid out for that paper.
// [Desktop.Print] is both for a document that is already laid out.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sync"
)

var (
	// ErrPrintFailed is matched by the errors of a print that did not happen
	// although nobody cancelled it.
	ErrPrintFailed = errors.New("shell: printing failed")
	// ErrPrintDocument is for a document the system cannot print: it is
	// empty, unreadable, or lacks what this system needs.
	ErrPrintDocument = fmt.Errorf("%w: not a document this system can print", ErrPrintFailed)
	// ErrPrintSettings is for settings that are out of range or name no
	// printer.
	ErrPrintSettings = fmt.Errorf("%w: the settings cannot be used", ErrPrintFailed)
)

// PageRange is pages From to To of a document, counted from 1, both included.
type PageRange struct{ From, To int }

// PrintSettings is what the person can choose for a print. Zero fields mean
// the printer's own. A dialog may not offer all of them: macOS has no choice
// of colour here, and Windows offers no paper by name, only its own list.
type PrintSettings struct {
	// Printer is the system's name of the printer.
	Printer string
	// Copies is the number of copies; zero means one.
	Copies int
	// Pages are the ranges to print, in ascending order; none means all.
	Pages []PageRange
	// PaperName is a PWG 5101.1 name, such as "iso_a4_210x297mm".
	PaperName string
	// PaperWidth and PaperHeight are the paper in points (1/72 inch), upright.
	PaperWidth, PaperHeight float64
	// Landscape turns the paper.
	Landscape bool
	// Monochrome prints without colour.
	Monochrome bool
	// Collate orders copies as whole documents.
	Collate bool
}

// PrintDialog is what a print dialog opens with.
type PrintDialog struct {
	// Title names the dialog and the job in the print queue.
	Title string
	// Settings are those the dialog starts from.
	Settings PrintSettings
	// Pages is the number of pages of the document, which bounds the ranges
	// that can be chosen; zero when it is laid out only afterwards.
	Pages int
	// Parent is the window the dialog belongs to; nil takes [WithParent]'s.
	// macOS's panel stands alone.
	Parent Parent
}

// PrintDocument is the laid-out document of a job. Linux and macOS print PDF;
// Windows prints pictures of the pages, which Render draws.
type PrintDocument struct {
	// PDF is the document, one PDF page to a printed page, of at most 256 MiB.
	PDF []byte
	// Pages is the number of pages. Zero is allowed with PDF on Linux, where
	// [PrintResult.Pages] then counts only the ranges, and on macOS.
	Pages int
	// Render draws page i, from 0, of the whole sheet at about dpi dots to the
	// inch. It is used on Windows, where it is called on the goroutine of
	// Print.
	Render func(i int, dpi float64) (image.Image, error)
	// OutputFile writes the job to this file instead of a printer: on Windows
	// it is what a print-to-file driver writes, on macOS a PDF. Linux's dialog
	// offers print-to-file itself and refuses it.
	OutputFile string
}

// PrintResult is what became of a print.
type PrintResult struct {
	// Pages is the number of pages of the document that went to the printer:
	// those of the ranges chosen. Copies are not counted.
	Pages int
}

const (
	maxPrintPDF    = 256 << 20
	maxPrintCopies = 9999
	maxPrintPages  = 1 << 20
	maxPageRanges  = 1000
	maxPaper       = 1 << 16 // points
)

// check refuses settings out of range.
func (s PrintSettings) check() error {
	bad := func(v float64) bool { return !(v >= 0 && v <= maxPaper) || math.IsNaN(v) }
	if s.Copies < 0 || s.Copies > maxPrintCopies || len(s.Pages) > maxPageRanges || bad(s.PaperWidth) || bad(s.PaperHeight) {
		return ErrPrintSettings
	}
	last := 0
	for _, r := range s.Pages {
		if r.From <= last || r.To < r.From || r.To > maxPrintPages {
			return fmt.Errorf("%w: page range %d to %d", ErrPrintSettings, r.From, r.To)
		}
		last = r.To
	}
	return nil
}

// chosen counts the pages of the ranges among total; a total of 0 is unknown.
func (s PrintSettings) chosen(total int) int {
	if len(s.Pages) == 0 {
		return total
	}
	n := 0
	for _, r := range s.Pages {
		to := r.To
		if total > 0 {
			to = min(to, total)
		}
		n += max(to-r.From+1, 0)
	}
	return n
}

// printJobber is a system's side of a session.
type printJobber interface {
	print(ctx context.Context, doc PrintDocument) (PrintResult, error)
	close()
}

// printSystem is a nativeDesktop that prints.
type printSystem interface {
	printDialog(context.Context, PrintDialog) (printJobber, PrintSettings, error)
	openPrinter(context.Context, PrintSettings) (printJobber, PrintSettings, error)
}

// PrintSession is one print the person agreed to, waiting for its document.
// Close it.
type PrintSession struct {
	settings PrintSettings

	mu  sync.Mutex
	job printJobber // nil once closed
}

func newSession(job printJobber, s PrintSettings) *PrintSession {
	return &PrintSession{settings: s, job: job}
}

// Settings returns what was chosen: lay the document out for this paper.
func (s *PrintSession) Settings() PrintSettings {
	out := s.settings
	out.Pages = slices.Clone(out.Pages)
	return out
}

// Print sends the document to the printer. A job the person stops in the
// system's own windows returns [ErrCanceled].
func (s *PrintSession) Print(ctx context.Context, doc PrintDocument) (PrintResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return PrintResult{}, ErrClosed
	}
	if len(doc.PDF) > maxPrintPDF || doc.Pages < 0 || doc.Pages > maxPrintPages || len(doc.PDF) == 0 && doc.Render == nil {
		return PrintResult{}, fmt.Errorf("%w: %d bytes, %d pages", ErrPrintDocument, len(doc.PDF), doc.Pages)
	}
	if err := ctx.Err(); err != nil {
		return PrintResult{}, err
	}
	return s.job.print(ctx, doc)
}

// Close ends the session.
func (s *PrintSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil {
		s.job.close()
		s.job = nil
	}
	return nil
}

// PrintDialog shows the system's print dialog and waits for the person: the
// print portal's on Linux, the common print dialog on Windows and the print
// panel on macOS. It returns [ErrCanceled] when they closed it, the context's
// error when ctx ended first, and an [*UnavailableError] where the system has
// none.
//
// Ending ctx closes the dialog, with one exception: the print dialog of
// Windows 11 belongs to the system and a program cannot close it. The call
// still returns, within seconds, and the parent window takes input again, but
// the dialog may stay until the person closes it. What they answer then is
// dropped: nothing is printed.
//
// On Windows the parent window takes no input while the dialog is open, and
// its thread must be taking its messages.
func (d *Desktop) PrintDialog(ctx context.Context, dialog PrintDialog) (*PrintSession, error) {
	if err := dialog.Settings.check(); err != nil {
		return nil, err
	}
	if dialog.Pages < 0 || dialog.Pages > maxPrintPages {
		return nil, ErrPrintSettings
	}
	dialog.Parent = d.orDefault(dialog.Parent)
	if d.native == nil {
		return d.portalPrintDialog(ctx, dialog)
	}
	p, ok := d.native.(printSystem)
	if !ok {
		return nil, &UnavailableError{Service: "printing", Requirement: "a system with a print dialog"}
	}
	job, settings, err := p.printDialog(ctx, dialog)
	if err != nil {
		return nil, err
	}
	return newSession(job, settings), nil
}

// PrinterSession prints with settings and no dialog, on Windows and macOS: a
// report printed to a named printer, or to a file. The Linux portal prints only
// what one of its dialogs agreed to, so there it is an [*UnavailableError].
func (d *Desktop) PrinterSession(ctx context.Context, settings PrintSettings) (*PrintSession, error) {
	if err := settings.check(); err != nil {
		return nil, err
	}
	p, ok := d.native.(printSystem)
	if !ok {
		return nil, &UnavailableError{Service: "printing without a dialog", Requirement: "Windows or macOS"}
	}
	job, settings, err := p.openPrinter(ctx, settings)
	if err != nil {
		return nil, err
	}
	return newSession(job, settings), nil
}

// Print shows the print dialog and prints doc as the person chooses. A dialog
// the person closed, or a job they stopped, returns [ErrCanceled].
func (d *Desktop) Print(ctx context.Context, dialog PrintDialog, doc PrintDocument) (PrintResult, error) {
	if dialog.Pages == 0 {
		dialog.Pages = doc.Pages
	}
	s, err := d.PrintDialog(ctx, dialog)
	if err != nil {
		return PrintResult{}, err
	}
	defer s.Close()
	return s.Print(ctx, doc)
}
