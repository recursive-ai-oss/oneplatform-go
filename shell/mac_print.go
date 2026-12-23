//go:build darwin && !ios && (amd64 || arm64)

package shell

// Printing: NSPrintPanel asks, and PDFKit's NSPrintOperation prints what it
// answered (https://developer.apple.com/documentation/appkit/nsprintpanel,
// https://developer.apple.com/documentation/pdfkit/pdfdocument).

import (
	"context"
	"fmt"

	macwin "recursiveai.org/go/oneplatform/internal/darwin"
	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// panelJob is the job whose panel is running. Main thread only.
var panelJob *macJob

// macJob holds the NSPrintInfo a session prints with. Main thread only.
type macJob struct {
	d     *macDesktop
	title string
	info  ns.ID
}

func (d *macDesktop) printDialog(ctx context.Context, dialog PrintDialog) (printJobber, PrintSettings, error) {
	job := &macJob{d: d, title: dialog.Title}
	// The panel runs a modal loop inside the call below; ending ctx stops it
	// from a function that loop performs.
	stop := context.AfterFunc(ctx, func() {
		c, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		_ = macwin.OnMain(c, func() {
			if panelJob == job {
				macwin.StopModal()
			}
		})
	})
	defer stop()
	var settings PrintSettings
	var failed error
	err := d.do(ctx, func() {
		if failed = job.open(dialog.Settings); failed != nil {
			return
		}
		if failed = job.ask(ctx); failed == nil {
			settings = job.read()
		}
	})
	if err == nil {
		err = failed
	}
	if err != nil {
		job.close()
		return nil, PrintSettings{}, err
	}
	return job, settings, nil
}

func (d *macDesktop) openPrinter(ctx context.Context, s PrintSettings) (printJobber, PrintSettings, error) {
	job := &macJob{d: d}
	var settings PrintSettings
	var failed error
	err := d.do(ctx, func() {
		if failed = job.open(s); failed == nil {
			settings = job.read()
		}
	})
	if err == nil {
		err = failed
	}
	if err != nil {
		job.close()
		return nil, PrintSettings{}, err
	}
	return job, settings, nil
}

// open makes the job's print information from the shared one and s.
func (j *macJob) open(s PrintSettings) error {
	shared := ns.Send(ns.Class("NSPrintInfo"), "sharedPrintInfo")
	if shared == 0 {
		return macUnavailable("macOS printing", "the print system", nil)
	}
	j.info = ns.Send(shared, "copy")
	if s.Printer != "" {
		printer := ns.Send(ns.Class("NSPrinter"), "printerWithName:", ns.String(s.Printer))
		if printer == 0 {
			return fmt.Errorf("%w: no printer %q", ErrPrintSettings, s.Printer)
		}
		ns.Send(j.info, "setPrinter:", printer)
	}
	var landscape uintptr
	if s.Landscape {
		landscape = 1
	}
	ns.Send(j.info, "setOrientation:", landscape)
	if s.PaperName != "" {
		ns.Send(j.info, "setPaperName:", ns.String(s.PaperName))
	}
	if w, h := s.PaperWidth, s.PaperHeight; w > 0 && h > 0 {
		// The paper size of NSPrintInfo is that of the turned sheet.
		if s.Landscape {
			w, h = h, w
		}
		ns.SendF(j.info, "setPaperSize:", nil, w, h)
	}
	if s.Copies > 0 {
		j.set("NSPrintCopies", number(s.Copies))
	}
	if s.Collate {
		j.set("NSPrintMustCollate", number(1))
	}
	// The panel holds one range: from the first page of the first to the last
	// of the last.
	if n := len(s.Pages); n > 0 {
		j.set("NSPrintAllPages", number(0))
		j.set("NSPrintFirstPage", number(s.Pages[0].From))
		j.set("NSPrintLastPage", number(s.Pages[n-1].To))
	}
	// The document has its own margins.
	for _, margin := range []string{"setTopMargin:", "setBottomMargin:", "setLeftMargin:", "setRightMargin:"} {
		ns.SendF(j.info, margin, nil, 0)
	}
	return nil
}

func number(n int) ns.ID { return ns.Send(ns.Class("NSNumber"), "numberWithInteger:", uintptr(n)) }

func (j *macJob) set(key string, value ns.ID) {
	ns.Send(ns.Send(j.info, "dictionary"), "setObject:forKey:", value, ns.Constant(key))
}

func (j *macJob) value(key string) ns.ID {
	return ns.Send(ns.Send(j.info, "dictionary"), "objectForKey:", ns.Constant(key))
}

// read is the settings in the job's print information.
func (j *macJob) read() PrintSettings {
	var s PrintSettings
	text := func(obj ns.ID, selector string) string {
		v, _ := ns.GoString(ns.Send(obj, selector), 1024)
		return v
	}
	s.Printer = text(ns.Send(j.info, "printer"), "name")
	s.PaperName = text(j.info, "paperName")
	s.Landscape = ns.Send(j.info, "orientation") == 1
	size := ns.GetPoint(j.info, "paperSize")
	s.PaperWidth, s.PaperHeight = min(size.X, size.Y), max(size.X, size.Y)
	if v := j.value("NSPrintCopies"); v != 0 {
		s.Copies = int(min(ns.Send(v, "integerValue"), maxPrintCopies))
	}
	if v := j.value("NSPrintMustCollate"); v != 0 {
		s.Collate = ns.Bool(v, "boolValue")
	}
	if all := j.value("NSPrintAllPages"); all != 0 && !ns.Bool(all, "boolValue") {
		r := PageRange{1, maxPrintPages}
		if v := j.value("NSPrintFirstPage"); v != 0 {
			r.From = int(min(max(ns.Send(v, "integerValue"), 1), maxPrintPages))
		}
		if v := j.value("NSPrintLastPage"); v != 0 {
			r.To = int(min(max(ns.Send(v, "integerValue"), uintptr(r.From)), maxPrintPages))
		}
		s.Pages = []PageRange{r}
	}
	return s
}

// ask runs the print panel, which writes the choices into the information.
func (j *macJob) ask(ctx context.Context) error {
	if panelJob != nil {
		return macUnavailable("macOS print panel", "no other print panel open: there is one at a time", nil)
	}
	panel := ns.Send(ns.Class("NSPrintPanel"), "printPanel")
	if panel == 0 {
		return macUnavailable("macOS print panel", "a window server session", nil)
	}
	// Copies, page range, paper size and orientation.
	ns.Send(panel, "setOptions:", ns.Send(panel, "options")|1|2|4|8)
	ns.Send(ns.Send(ns.Class("NSApplication"), "sharedApplication"), "activateIgnoringOtherApps:", 1)
	if err := ctx.Err(); err != nil {
		return err
	}
	panelJob = j
	awake := macwin.KeepModalAwake()
	response := ns.Send(panel, "runModalWithPrintInfo:", j.info)
	awake()
	panelJob = nil
	if err := ctx.Err(); err != nil {
		return err
	}
	if response != 1 { // NSModalResponseOK
		return ErrCanceled
	}
	return nil
}

func (j *macJob) print(ctx context.Context, doc PrintDocument) (result PrintResult, err error) {
	if len(doc.PDF) == 0 {
		return result, fmt.Errorf("%w: macOS prints PDF", ErrPrintDocument)
	}
	var failed error
	err = j.d.do(ctx, func() { result, failed = j.run(doc) })
	if err == nil {
		err = failed
	}
	return result, err
}

func (j *macJob) run(doc PrintDocument) (PrintResult, error) {
	none := PrintResult{}
	if ns.LoadFramework("PDFKit") != nil {
		if err := ns.LoadFramework("Quartz"); err != nil {
			return none, macUnavailable("macOS printing", "the PDFKit framework", err)
		}
	}
	document := ns.Send(ns.Send(ns.Class("PDFDocument"), "alloc"), "initWithData:", ns.Data(doc.PDF))
	if document == 0 {
		return none, fmt.Errorf("%w: not a PDF document", ErrPrintDocument)
	}
	defer ns.Release(document)
	pages := int(min(ns.Send(document, "pageCount"), maxPrintPages))
	if pages <= 0 {
		return none, fmt.Errorf("%w: a document without pages", ErrPrintDocument)
	}
	if doc.OutputFile != "" {
		ns.Send(j.info, "setJobDisposition:", ns.Constant("NSPrintSaveJob"))
		j.set("NSPrintJobSavingURL", ns.Send(ns.Class("NSURL"), "fileURLWithPath:", ns.String(doc.OutputFile)))
	}
	// kPDFPrintPageScaleDownToFit, pages turned to fit the paper.
	op := ns.Send(document, "printOperationForPrintInfo:scalingMode:autoRotate:", j.info, 2, 1)
	if op == 0 {
		return none, fmt.Errorf("%w: no print operation", ErrPrintFailed)
	}
	ns.Send(op, "setShowsPrintPanel:", 0)
	if doc.OutputFile != "" {
		ns.Send(op, "setShowsProgressPanel:", 0)
	}
	if j.title != "" {
		ns.Send(op, "setJobTitle:", ns.String(j.title))
	}
	if !ns.Bool(op, "runOperation") {
		disposition := ns.Send(ns.Send(op, "printInfo"), "jobDisposition")
		if ns.Bool(disposition, "isEqualToString:", ns.Constant("NSPrintCancelJob")) {
			return PrintResult{}, ErrCanceled
		}
		return none, fmt.Errorf("%w: the print system did not take the job", ErrPrintFailed)
	}
	return PrintResult{Pages: j.read().chosen(pages)}, nil
}

func (j *macJob) close() {
	if j.info != 0 {
		info := j.info
		j.info = 0
		// Without waiting: the main thread may be the one closing.
		go j.d.soon(func() { ns.Release(info) })
	}
}
