# Printing

`Print` shows the system's print dialog and prints what the person chooses.

```go
package app

import (
	"context"
	"errors"
	"image"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/shell"
)

// printReport prints a PDF of the given number of pages. render draws one page
// as a picture, which Windows prints.
func printReport(ctx context.Context, d *shell.Desktop, win *oneplatform.Window, pdf []byte, pages int,
	render func(i int, dpi float64) (image.Image, error)) error {
	res, err := d.Print(ctx,
		shell.PrintDialog{Title: "Report", Pages: pages, Parent: win},
		shell.PrintDocument{PDF: pdf, Pages: pages, Render: render})
	if errors.Is(err, shell.ErrCanceled) {
		return nil
	}
	_ = res.Pages // pages that went to the printer
	return err
}
```

Call it from a goroutine of its own, not the app's.

You bring the laid-out document. Linux and macOS print the PDF; Windows prints the pictures `Render` draws. To lay out after the person has chosen the paper, call `PrintDialog`, read `PrintSession.Settings`, then `PrintSession.Print`.

| | Linux | Windows | macOS | Browser |
|---|---|---|---|---|
| Dialog | print portal | common print dialog | print panel | none |
| Without a dialog (`PrinterSession`) | no | yes | yes | no |
| `OutputFile` | no: the dialog offers it | yes | yes, PDF | no |

Not every dialog offers every setting: macOS has no colour choice here, and Windows offers paper only from its own list. Windows 11's dialog cannot be closed by the program; a cancelled context still returns.
