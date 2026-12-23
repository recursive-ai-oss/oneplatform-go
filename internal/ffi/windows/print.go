//go:build windows

package windows

// Printing: the common print dialog (PrintDlgExW), the spooler's printer
// settings (DEVMODEW) and GDI's print jobs
// (https://learn.microsoft.com/windows/win32/printdocs/printdocs-printing).

import (
	"errors"
	"fmt"
	"math"
	"unsafe"
)

var (
	winspool      = systemLibrary("winspool.drv")
	comdlg32Print = systemLibrary("comdlg32.dll")

	pPrintDlgEx         = lazy(comdlg32Print, "PrintDlgExW")
	pOpenPrinter        = lazy(winspool, "OpenPrinterW")
	pClosePrinter       = lazy(winspool, "ClosePrinter")
	pDocumentProperties = lazy(winspool, "DocumentPropertiesW")
	pGetDefaultPrinter  = lazy(winspool, "GetDefaultPrinterW")
	pCreatePrinterDC    = lazy(gdi32, "CreateDCW")
	pGetDeviceCaps      = lazy(gdi32, "GetDeviceCaps")
	pStartDoc           = lazy(gdi32, "StartDocW")
	pStartPage          = lazy(gdi32, "StartPage")
	pEndPage            = lazy(gdi32, "EndPage")
	pEndDoc             = lazy(gdi32, "EndDoc")
	pAbortDoc           = lazy(gdi32, "AbortDoc")
	pSetStretchBltMode  = lazy(gdi32, "SetStretchBltMode")
	pPrintStretchDIBits = lazy(gdi32, "StretchDIBits")
)

var (
	// ErrPrintCancelled means the person closed the print dialog.
	ErrPrintCancelled = errors.New("windows: printing cancelled")
	// ErrNoPrinter means there is no printer of the name, or none at all.
	ErrNoPrinter = errors.New("windows: no such printer")
)

// PrintChoice is what a print dialog starts from and answers. Zero fields
// leave the printer's own setting.
type PrintChoice struct {
	Printer string
	Copies  int
	// Collate, Landscape and Monochrome are asked for when set.
	Collate, Landscape, Monochrome bool
	// Width and Height are the upright paper in points.
	Width, Height float64
	// Ranges are pages from, to, counted from 1.
	Ranges [][2]int
}

// Offsets of DEVMODEW's fields and the bits of dmFields
// (https://learn.microsoft.com/windows/win32/api/wingdi/ns-wingdi-devmodew).
const (
	dmFieldsAt      = 72
	dmOrientationAt = 76
	dmPaperSizeAt   = 78
	dmPaperLengthAt = 80
	dmPaperWidthAt  = 82
	dmCopiesAt      = 86
	dmColorAt       = 92
	dmCollateAt     = 100
	devModeFixed    = 102

	dmOrientation = 0x1
	dmPaperSize   = 0x2
	dmPaperLength = 0x4
	dmPaperWidth  = 0x8
	dmCopies      = 0x100
	dmColor       = 0x800
	dmCollate     = 0x8000
)

// paperSizes are the DMPAPER_ values of common sheets, in tenths of a
// millimetre.
var paperSizes = []struct{ id, width, height int }{
	{1, 2159, 2794}, {5, 2159, 3556}, {8, 2970, 4200}, {9, 2100, 2970}, {11, 1480, 2100},
}

func le16(b []byte, at int) int { return int(b[at]) | int(b[at+1])<<8 }

func put16(b []byte, at, v int) { b[at], b[at+1] = byte(v), byte(v>>8) }

// apply writes the choice into a DEVMODEW.
func (c PrintChoice) apply(mode []byte) {
	fields := uint32(le16(mode, dmFieldsAt)) | uint32(le16(mode, dmFieldsAt+2))<<16
	set := func(at, v int, bit uint32) {
		put16(mode, at, v)
		fields |= bit
	}
	if c.Landscape {
		set(dmOrientationAt, 2, dmOrientation)
	} else {
		set(dmOrientationAt, 1, dmOrientation)
	}
	if c.Copies > 0 {
		set(dmCopiesAt, min(c.Copies, 9999), dmCopies)
	}
	if c.Collate {
		set(dmCollateAt, 1, dmCollate)
	}
	if c.Monochrome {
		set(dmColorAt, 1, dmColor)
	}
	if c.Width > 0 && c.Height > 0 {
		w, h := int(math.Round(c.Width*254/72)), int(math.Round(c.Height*254/72))
		fields &^= dmPaperSize | dmPaperLength | dmPaperWidth
		found := false
		for _, p := range paperSizes {
			if max(w-p.width, p.width-w) <= 10 && max(h-p.height, p.height-h) <= 10 {
				set(dmPaperSizeAt, p.id, dmPaperSize)
				found = true
			}
		}
		if !found && w < 0x8000 && h < 0x8000 {
			put16(mode, dmPaperSizeAt, 256) // DMPAPER_USER
			fields |= dmPaperSize
			set(dmPaperWidthAt, w, dmPaperWidth)
			set(dmPaperLengthAt, h, dmPaperLength)
		}
	}
	put16(mode, dmFieldsAt, int(fields&0xffff))
	put16(mode, dmFieldsAt+2, int(fields>>16))
}

// maxDevMode bounds a DEVMODEW with a driver's own data.
const maxDevMode = 1 << 20

// withBlock views a movable block while f runs.
func withBlock(h uintptr, f func([]byte)) {
	size, _ := pGlobalSize.Call(h)
	p, _ := pGlobalLock.Call(h)
	if p == 0 {
		return
	}
	defer pGlobalUnlock.Call(h)
	if b := OSBytes(p, int(min(size, maxDevMode))); b != nil {
		f(b)
	}
}

// DefaultPrinter is the name of the user's default printer, "" without one.
func DefaultPrinter() string {
	var name [512]uint16
	n := uint32(len(name))
	if r, _ := pGetDefaultPrinter.invoke(elems(name[:]), ref(&n)); r == 0 {
		return ""
	}
	return FromUTF16(name[:])
}

// devMode makes the settings block of a printer with the choice applied, as
// the movable block the print dialog takes. The driver checks it.
func devMode(printer string, c PrintChoice) (uintptr, error) {
	name := UTF16(printer)
	var h uintptr
	if r, _ := pOpenPrinter.invoke(elems(name), ref(&h), val(0)); r == 0 {
		return 0, fmt.Errorf("%w: %q", ErrNoPrinter, printer)
	}
	defer pClosePrinter.Call(h)
	// DocumentPropertiesW: the size, then the printer's defaults, then the
	// defaults merged with the changes (DM_OUT_BUFFER 2, DM_IN_BUFFER 8).
	r, _ := pDocumentProperties.invoke(val(0), val(h), elems(name), val(0), val(0), val(0))
	size := int(int32(r))
	if size < devModeFixed || size > maxDevMode {
		return 0, fmt.Errorf("windows: the settings of %q cannot be read", printer)
	}
	const moveable, zeroed = 0x2, 0x40
	block, _ := pGlobalAlloc.Call(moveable|zeroed, uintptr(size))
	if block == 0 {
		return 0, errors.New("windows: out of memory")
	}
	p, _ := pGlobalLock.Call(block)
	if r, _ := pDocumentProperties.invoke(val(0), val(h), elems(name), val(p), val(0), val(2)); int32(r) < 0 {
		pGlobalUnlock.Call(block)
		pGlobalFree.Call(block)
		return 0, fmt.Errorf("windows: the settings of %q cannot be read", printer)
	}
	c.apply(OSBytes(p, size))
	pDocumentProperties.invoke(val(0), val(h), elems(name), val(p), val(p), val(2|8))
	pGlobalUnlock.Call(block)
	return block, nil
}

// read is the choice a DEVMODEW holds.
func readDevMode(mode []byte) (c PrintChoice) {
	if len(mode) < devModeFixed {
		return c
	}
	var device [32]uint16
	for i := range device {
		device[i] = uint16(le16(mode, 2*i))
	}
	c.Printer = FromUTF16(device[:])
	fields := uint32(le16(mode, dmFieldsAt)) | uint32(le16(mode, dmFieldsAt+2))<<16
	c.Landscape = fields&dmOrientation != 0 && le16(mode, dmOrientationAt) == 2
	if fields&dmCopies != 0 {
		c.Copies = le16(mode, dmCopiesAt)
	}
	c.Collate = fields&dmCollate != 0 && le16(mode, dmCollateAt) == 1
	c.Monochrome = fields&dmColor != 0 && le16(mode, dmColorAt) == 1
	return c
}

type printPageRange struct{ from, to uint32 }

// printDlgEx is PRINTDLGEXW; the fields left blank are not used.
type printDlgEx struct {
	structSize                   uint32
	owner, devMode, devNames, dc uintptr
	flags                        uint32
	_, _                         uint32 // Flags2, ExclusionFlags
	nPageRanges, nMaxPageRanges  uint32
	pageRanges                   *printPageRange
	minPage, maxPage, copies     uint32
	_, _, _                      uintptr // hInstance, lpPrintTemplateName, lpCallback
	_                            uint32  // nPropertyPages
	_                            uintptr // lphPropertyPages
	startPage, resultAction      uint32
}

// PrintDC is the device of one print job.
type PrintDC struct {
	dc     uintptr
	opened bool // a document is under way
}

const maxRanges = 100

// ShowPrintDialog runs the common print dialog, modal to owner, which must be
// a window. The calling thread is in a single-threaded COM apartment. maxPage
// bounds the page ranges offered.
func ShowPrintDialog(owner uintptr, c PrintChoice, maxPage int) (*PrintDC, PrintChoice, error) {
	ranges := make([]printPageRange, maxRanges)
	n := 0
	for _, r := range c.Ranges {
		if n < maxRanges && r[0] >= 1 && r[1] >= r[0] && r[1] <= maxPage {
			ranges[n] = printPageRange{uint32(r[0]), uint32(r[1])}
			n++
		}
	}
	// PD_RETURNDC, PD_USEDEVMODECOPIESANDCOLLATE, PD_NOSELECTION,
	// PD_NOCURRENTPAGE
	pd := printDlgEx{owner: owner, flags: 0x100 | 0x40000 | 0x4 | 0x800000, nMaxPageRanges: maxRanges,
		pageRanges: &ranges[0], nPageRanges: uint32(n), minPage: 1, maxPage: uint32(max(maxPage, 1)), copies: 1,
		startPage: 0xffffffff}
	if n > 0 {
		pd.flags |= 0x2 // PD_PAGENUMS
	}
	if maxPage <= 1 {
		pd.flags |= 0x8 // PD_NOPAGENUMS
	}
	pd.structSize = uint32(unsafe.Sizeof(pd))
	if printer := c.Printer; printer != "" || DefaultPrinter() != "" {
		if printer == "" {
			printer = DefaultPrinter()
		}
		mode, err := devMode(printer, c)
		if err != nil && c.Printer != "" {
			return nil, c, err
		}
		pd.devMode = mode
	}
	r, _ := pPrintDlgEx.invoke(ref(&pd))
	defer func() {
		for _, h := range []uintptr{pd.devMode, pd.devNames} {
			if h != 0 {
				pGlobalFree.Call(h)
			}
		}
	}()
	if hr := HRESULT(int32(r)); hr.Failed() {
		return nil, c, fmt.Errorf("windows: print dialog: %w", hr)
	}
	if pd.resultAction != 1 || pd.dc == 0 { // PD_RESULT_PRINT
		if pd.dc != 0 {
			pDeleteDC.Call(pd.dc)
		}
		return nil, c, ErrPrintCancelled
	}
	var chosen PrintChoice
	if pd.devMode != 0 {
		withBlock(pd.devMode, func(b []byte) { chosen = readDevMode(b) })
	}
	if pd.flags&0x2 != 0 {
		for _, r := range ranges[:min(pd.nPageRanges, maxRanges)] {
			chosen.Ranges = append(chosen.Ranges, [2]int{int(r.from), int(r.to)})
		}
	}
	dc := &PrintDC{dc: pd.dc}
	dc.paper(&chosen)
	return dc, chosen, nil
}

// OpenPrintDC opens a job's device with no dialog; "" is the default printer.
func OpenPrintDC(c PrintChoice) (*PrintDC, PrintChoice, error) {
	printer := c.Printer
	if printer == "" {
		if printer = DefaultPrinter(); printer == "" {
			return nil, c, ErrNoPrinter
		}
	}
	mode, err := devMode(printer, c)
	if err != nil {
		return nil, c, err
	}
	defer pGlobalFree.Call(mode)
	p, _ := pGlobalLock.Call(mode)
	defer pGlobalUnlock.Call(mode)
	name := UTF16(printer)
	r, _ := pCreatePrinterDC.invoke(val(0), elems(name), val(0), val(p))
	if r == 0 {
		return nil, c, fmt.Errorf("%w: %q", ErrNoPrinter, printer)
	}
	var chosen PrintChoice
	withBlock(mode, func(b []byte) { chosen = readDevMode(b) })
	chosen.Printer, chosen.Ranges = printer, c.Ranges
	dc := &PrintDC{dc: r}
	dc.paper(&chosen)
	return dc, chosen, nil
}

// Sheet describes the paper of the device in its own dots.
type Sheet struct {
	Width, Height int // of the whole sheet
	Left, Top     int // the margin the printer cannot reach
	DPIX, DPIY    int
}

// Sheet reads the paper (GetDeviceCaps).
func (p *PrintDC) Sheet() Sheet {
	value := func(index uintptr) int {
		r, _ := pGetDeviceCaps.Call(p.dc, index)
		return int(int32(r))
	}
	// LOGPIXELSX, LOGPIXELSY, PHYSICALWIDTH, PHYSICALHEIGHT and the offsets.
	return Sheet{Width: value(110), Height: value(111), Left: value(112), Top: value(113), DPIX: value(88), DPIY: value(90)}
}

func (p *PrintDC) paper(c *PrintChoice) {
	s := p.Sheet()
	if s.DPIX > 0 && s.DPIY > 0 {
		w, h := float64(s.Width)*72/float64(s.DPIX), float64(s.Height)*72/float64(s.DPIY)
		c.Width, c.Height = min(w, h), max(w, h)
	}
}

// docInfo is DOCINFOW.
type docInfo struct {
	size         int32
	name, output *uint16
	_            *uint16 // lpszDatatype
	_            uint32  // fwType
}

// Start begins the document (StartDocW); output, when not empty, is the file
// the job is written to. It reports ErrPrintCancelled when the person backs
// out of the driver's own window.
func (p *PrintDC) Start(title, output string) error {
	if title == "" {
		title = "Document"
	}
	info := docInfo{name: &UTF16(title)[0]}
	if output != "" {
		info.output = &UTF16(output)[0]
	}
	info.size = int32(unsafe.Sizeof(info))
	r, e := pStartDoc.invoke(val(p.dc), ref(&info))
	if int32(r) <= 0 {
		if e == 1223 { // ERROR_CANCELLED
			return ErrPrintCancelled
		}
		return &LastError{"StartDocW", e}
	}
	p.opened = true
	return nil
}

// Page prints one page: pixels are w by h BGRA rows from the top, drawn into
// the rectangle x, y, dw, dh of the sheet.
func (p *PrintDC) Page(pixels []byte, w, h, x, y, dw, dh int) error {
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 || len(pixels) < w*h*4 {
		return errors.New("windows: a page picture of the wrong size")
	}
	if r, e := pStartPage.Call(p.dc); int32(r) <= 0 {
		return &LastError{"StartPage", e}
	}
	s := p.Sheet()
	pSetStretchBltMode.Call(p.dc, 4) // HALFTONE
	header := BitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, Bits: 32, Compression: BI_RGB}
	header.Size = uint32(unsafe.Sizeof(header))
	// The origin of the device is the corner of the printable area.
	r, e := pPrintStretchDIBits.invoke(val(p.dc), val(uintptr(x-s.Left)), val(uintptr(y-s.Top)), val(uintptr(dw)), val(uintptr(dh)),
		val(0), val(0), val(uintptr(w)), val(uintptr(h)), elems(pixels), ref(&header), val(0), val(0x00cc0020))
	if r == 0 || int32(r) == -1 {
		return &LastError{"StretchDIBits", e}
	}
	if r, e := pEndPage.Call(p.dc); int32(r) <= 0 {
		return &LastError{"EndPage", e}
	}
	return nil
}

// End hands the finished document to the spooler.
func (p *PrintDC) End() error {
	if r, e := pEndDoc.Call(p.dc); int32(r) <= 0 {
		return &LastError{"EndDoc", e}
	}
	p.opened = false
	return nil
}

// Abort discards a document under way.
func (p *PrintDC) Abort() {
	if p.opened {
		pAbortDoc.Call(p.dc)
		p.opened = false
	}
}

// Close frees the device, discarding an unfinished document.
func (p *PrintDC) Close() {
	if p.dc != 0 {
		p.Abort()
		pDeleteDC.Call(p.dc)
		p.dc = 0
	}
}
