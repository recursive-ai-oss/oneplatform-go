package capture

import (
	"context"
	"image"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ScreenshotFile takes a screenshot that stays as a file and returns its file:
// URI. Use it when the person keeps the picture, or chooses what is captured;
// use [Capture] and its relatives for pixels to work with. The file is the
// caller's: nothing removes it.
//
// On Linux the desktop's Screenshot portal takes and saves the picture, under
// X11 too unless [WithBackend] names X11; with [WithInteractive] the person
// chooses what to capture. On Windows the picture is a PNG in the temporary
// directory, of every display or, interactive, of a dragged region; on macOS
// likewise of every display, and interactive is an [*UnavailableError].
//
// When the person backs out the error matches shell.ErrCanceled.
func ScreenshotFile(ctx context.Context, opts ...Option) (uri string, err error) {
	b, cfg := resolve(opts)
	if cfg.backend == Auto && b == X11 && runtime.GOOS != "windows" {
		b = ScreenshotPortal
	}
	var img *Image
	switch b {
	case ScreenshotPortal:
		return portalFile(ctx, cfg)
	case Windows:
		if cfg.interactive {
			img, err = CaptureRegion(ctx)
		} else {
			// Cut to the desktop by CaptureRect.
			img, err = CaptureRect(ctx, image.Rect(-1<<20, -1<<20, 1<<20, 1<<20))
		}
	case Quartz:
		if cfg.interactive {
			return "", &UnavailableError{Service: serviceName, Requirement: "a region picker, which macOS offers to no program"}
		}
		var displays []Display
		if displays, err = quartzDisplays(ctx); err == nil {
			var all image.Rectangle
			for _, d := range displays {
				r := d.Bounds
				all = all.Union(image.Rect(r.X, r.Y, r.Right(), r.Bottom()))
			}
			img, err = CaptureRect(ctx, all)
		}
	default:
		img, err = Capture(ctx, 0, opts...)
	}
	if err != nil {
		return "", err
	}
	return saveTemp(img)
}

func saveTemp(img *Image) (string, error) {
	f, err := os.CreateTemp("", "screenshot-*.png")
	if err != nil {
		return "", err
	}
	err = img.WritePNG(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	p := filepath.ToSlash(f.Name())
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String(), nil
}
