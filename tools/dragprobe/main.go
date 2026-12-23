// Command dragprobe tries drag and drop between two programs. Run one with
// -role target and one with -role source, then press in the source's window
// and drag onto the target's. Both print what happens, one line each, and exit
// when the drag is over.
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func main() {
	role := flag.String("role", "target", "target or source")
	wait := flag.Duration("timeout", time.Minute, "give up after")
	flag.Parse()
	if err := run(*role, *wait); err != nil {
		fmt.Fprintln(os.Stderr, "dragprobe:", err)
		os.Exit(1)
	}
}

func run(role string, wait time.Duration) error {
	if role != "target" && role != "source" {
		return fmt.Errorf("no role %q", role)
	}
	app, err := oneplatform.New()
	if err != nil {
		return err
	}
	defer app.Close()
	w, err := app.NewWindow(oneplatform.WithTitle("dragprobe "+role), oneplatform.WithPixelSize(300, 200))
	if err != nil {
		return err
	}
	color := uint32(0xff2060c0)
	if role == "target" {
		color = 0xff20a040
		if err := w.SetAcceptDrops(true); err != nil {
			return err
		}
	}
	if err := w.FillSolid(color); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	fmt.Println("ready", app.Backend())
	px, py := float32(math.NaN()), float32(0) // where the button went down
	for ev := range app.Events(ctx) {
		switch e := ev.(type) {
		case event.Resize:
			_ = w.FillSolid(color)
		case event.PointerButton:
			if e.Button == event.ButtonLeft && e.Down {
				px, py = e.X, e.Y
			} else if e.Button == event.ButtonLeft {
				px = float32(math.NaN())
			}
		case event.PointerMove:
			if role == "source" && math.Abs(float64(e.X-px))+math.Abs(float64(e.Y-py)) > 5 {
				px = float32(math.NaN())
				data := oneplatform.DragData{Text: "dragged by dragprobe", Files: []string{self}}
				if err := w.StartDrag(data, event.DragCopy|event.DragMove); err != nil {
					return err
				}
				fmt.Println("started")
			}
		case event.DragEnter:
			fmt.Println("enter", e.Offer.Formats(), e.Offer.Allowed())
			e.Offer.Accept(event.DragCopy)
		case event.DragOver:
			e.Offer.Accept(event.DragCopy)
		case event.DragLeave:
			fmt.Println("leave")
		case event.Drop:
			var err error
			var text string
			if e.Offer.HasText() {
				if text, err = e.Offer.Text(); err != nil {
					return err
				}
			}
			var files []string
			if e.Offer.HasFiles() {
				if files, err = e.Offer.Files(); err != nil {
					return err
				}
			}
			fmt.Printf("drop %q %d file(s) %v\n", text, len(files), len(files) == 1 && files[0] == self)
			e.Offer.Finish(event.DragCopy)
			// Let the answer reach the source before the connection closes.
			{
				wctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
				_ = app.Wait(wctx)
				cancel()
			}
			return nil
		case event.DragDone:
			fmt.Println("done", e.Action)
			return nil
		case event.CloseRequested:
			return nil
		}
	}
	return fmt.Errorf("no drag within %v", wait)
}
