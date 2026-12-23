package shell

// The XDG desktop portal's Print interface
// (https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.Print.html):
// PreparePrint shows the dialog and answers a token; Print takes the document
// as a descriptor and that token.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"recursiveai.org/go/oneplatform/dbus"
)

const printIface = "org.freedesktop.portal.Print"

const pointsPerMM = 72 / 25.4

type portalJob struct {
	d             *Desktop
	title, parent string
	token         uint32
	settings      PrintSettings
}

func (d *Desktop) portalPrintDialog(ctx context.Context, dialog PrintDialog) (*PrintSession, error) {
	parent := parentString(dialog.Parent)
	d.conn.RegisterPortalApp(ctx)
	if !d.PortalAvailable(ctx, Portal(printIface)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, &UnavailableError{Service: printIface, Interface: printIface, BusName: portalService,
			Requirement: "a desktop portal backend that offers printing, such as xdg-desktop-portal-gtk or -kde"}
	}
	settings, setup := portalSettings(dialog.Settings)
	opts := map[string]dbus.Variant{"modal": bv(true)}
	res, err := d.portalRequest(ctx, printIface, "PreparePrint", opts, parent, dialog.Title, settings, setup)
	if err != nil {
		return nil, unavailable(err, printIface, portalService, "a print portal")
	}
	if res.Code == 1 {
		return nil, ErrCanceled
	}
	if err := responseError(printIface, res.Code); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPrintFailed, err)
	}
	job := &portalJob{d: d, title: dialog.Title, parent: parent}
	job.token, _ = res.Results["token"].Value.(uint32)
	job.settings = chosenSettings(dict(res.Results["settings"]), dict(res.Results["page-setup"]))
	return newSession(job, job.settings), nil
}

// portalSettings are the hints for the dialog's first state: every setting is
// a string, and page ranges count from 0.
func portalSettings(s PrintSettings) (settings, setup map[string]dbus.Variant) {
	settings, setup = map[string]dbus.Variant{}, map[string]dbus.Variant{}
	orientation := "portrait"
	if s.Landscape {
		orientation = "landscape"
	}
	settings["orientation"] = sv(orientation)
	setup["Orientation"] = sv(orientation)
	if s.Printer != "" {
		settings["printer"] = sv(s.Printer)
	}
	if s.Copies > 0 {
		settings["n-copies"] = sv(strconv.Itoa(s.Copies))
	}
	if s.Collate {
		settings["collate"] = sv("true")
	}
	if s.Monochrome {
		settings["use-color"] = sv("false")
	}
	if len(s.Pages) > 0 {
		var ranges []string
		for _, r := range s.Pages {
			if r.From == r.To {
				ranges = append(ranges, strconv.Itoa(r.From-1))
			} else {
				ranges = append(ranges, strconv.Itoa(r.From-1)+"-"+strconv.Itoa(r.To-1))
			}
		}
		settings["print-pages"] = sv("ranges")
		settings["page-ranges"] = sv(strings.Join(ranges, ","))
	}
	if s.PaperName != "" {
		settings["paper-format"] = sv(s.PaperName)
		setup["Name"] = sv(s.PaperName)
	}
	if s.PaperWidth > 0 && s.PaperHeight > 0 {
		w, h := s.PaperWidth/pointsPerMM, s.PaperHeight/pointsPerMM
		settings["paper-width"] = sv(strconv.FormatFloat(w, 'f', 2, 64))
		settings["paper-height"] = sv(strconv.FormatFloat(h, 'f', 2, 64))
		setup["Width"] = dbus.Variant{Sig: "d", Value: w}
		setup["Height"] = dbus.Variant{Sig: "d", Value: h}
	}
	return settings, setup
}

// dict reads an a{sv} that arrived inside a variant.
func dict(v dbus.Variant) map[string]any {
	out := map[string]any{}
	switch x := v.Value.(type) {
	case map[string]dbus.Variant:
		for k, e := range x {
			out[k] = e.Value
		}
	case []dbus.DictEntry:
		for _, e := range x {
			if k, ok := e.Key.(string); ok {
				if inner, ok := e.Value.(dbus.Variant); ok {
					out[k] = inner.Value
				}
			}
		}
	}
	return out
}

// chosenSettings reads what the dialog answered. It comes from another
// process: what does not parse or is out of range is left unset.
func chosenSettings(settings, setup map[string]any) PrintSettings {
	text := func(m map[string]any, key string) string {
		s, _ := m[key].(string)
		return s
	}
	length := func(s string, v any) float64 {
		mm, ok := v.(float64)
		if !ok {
			mm, _ = strconv.ParseFloat(s, 64)
		}
		if !(mm > 0 && mm*pointsPerMM <= maxPaper) || math.IsNaN(mm) {
			return 0
		}
		return mm * pointsPerMM
	}
	out := PrintSettings{
		Printer:     text(settings, "printer"),
		PaperName:   text(settings, "paper-format"),
		PaperWidth:  length(text(settings, "paper-width"), setup["Width"]),
		PaperHeight: length(text(settings, "paper-height"), setup["Height"]),
		Collate:     text(settings, "collate") == "true",
		Monochrome:  text(settings, "use-color") == "false",
	}
	orientation := text(settings, "orientation")
	if orientation == "" {
		orientation = text(setup, "Orientation")
	}
	out.Landscape = strings.HasSuffix(orientation, "landscape")
	if n, err := strconv.Atoi(text(settings, "n-copies")); err == nil && n > 0 && n <= maxPrintCopies {
		out.Copies = n
	}
	if text(settings, "print-pages") == "ranges" {
		list := text(settings, "page-ranges")
		if len(list) > 16<<10 {
			return out
		}
		for _, part := range strings.Split(list, ",") {
			from, to, both := strings.Cut(strings.TrimSpace(part), "-")
			if !both {
				to = from
			}
			a, errA := strconv.Atoi(from)
			b, errB := strconv.Atoi(to)
			if errA == nil && errB == nil && a >= 0 && b >= a && b < maxPrintPages {
				out.Pages = append(out.Pages, PageRange{a + 1, b + 1})
			}
		}
		if out.check() != nil {
			out.Pages = nil
		}
	}
	return out
}

func (j *portalJob) close() {}

func (j *portalJob) print(ctx context.Context, doc PrintDocument) (PrintResult, error) {
	if len(doc.PDF) == 0 {
		return PrintResult{}, fmt.Errorf("%w: the portal prints PDF", ErrPrintDocument)
	}
	if doc.OutputFile != "" {
		return PrintResult{}, &UnavailableError{Service: "printing to a named file",
			Requirement: "Windows or macOS; the portal's dialog offers print-to-file"}
	}
	file, err := unnamedFile(doc.PDF)
	if err != nil {
		return PrintResult{}, fmt.Errorf("%w: %w", ErrPrintFailed, err)
	}
	defer file.Close()
	opts := map[string]dbus.Variant{"modal": bv(true), "token": {Sig: "u", Value: j.token}}
	res, err := j.d.portalRequest(ctx, printIface, "Print", opts, j.parent, j.title, file)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrClosed) {
			return PrintResult{}, err
		}
		return PrintResult{}, fmt.Errorf("%w: %w", ErrPrintFailed, err)
	}
	if res.Code == 1 {
		return PrintResult{}, ErrCanceled
	}
	if err := responseError(printIface, res.Code); err != nil {
		return PrintResult{}, fmt.Errorf("%w: %w", ErrPrintFailed, err)
	}
	return PrintResult{Pages: j.settings.chosen(doc.Pages)}, nil
}

// unnamedFile holds data in a file that has no name left and is open for
// reading only, so that the portal cannot change what it was given.
func unnamedFile(data []byte) (*os.File, error) {
	w, err := os.CreateTemp(os.Getenv("XDG_RUNTIME_DIR"), "print-*.pdf")
	if err != nil {
		return nil, err
	}
	defer os.Remove(w.Name())
	defer w.Close()
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	return os.Open(w.Name())
}
