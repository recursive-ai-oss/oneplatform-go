package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/url"
	"os"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
)

// maxScreenshotFile bounds the file the portal hands back.
const maxScreenshotFile = 256 << 20

func portalCapture(ctx context.Context, cfg config) (*Image, error) {
	c := cfg.bus
	if c == nil {
		addr, err := dbus.SessionAddress()
		if err != nil {
			return nil, &UnavailableError{Service: serviceName, Requirement: "a session bus (DBUS_SESSION_BUS_ADDRESS) and the desktop's XDG Screenshot portal"}
		}
		if c, err = dbus.Dial(ctx, addr); err != nil {
			return nil, &UnavailableError{Service: serviceName, Requirement: "a reachable session bus: " + err.Error()}
		}
		defer c.Close()
	}
	c.RegisterPortalApp(ctx)
	vi, _ := dbus.MakeVariant(cfg.interactive)
	r, err := portalreq.Do(ctx, c, "org.freedesktop.portal.Screenshot", "Screenshot", []any{cfg.parent},
		map[string]dbus.Variant{"interactive": vi})
	if err != nil {
		var de *dbus.Error
		if errors.As(err, &de) && (de.Name == dbus.ErrNameUnknownMethod || de.Name == dbus.ErrNameUnknownInterface ||
			de.Name == dbus.ErrNameUnknownObject || de.Name == dbus.ErrNameServiceUnknown || de.Name == dbus.ErrNameNameHasNoOwner) {
			return nil, &UnavailableError{Service: serviceName, Requirement: "the desktop's XDG Screenshot portal backend (xdg-desktop-portal and a backend for your desktop)"}
		}
		return nil, err
	}
	if r.Code == 1 {
		return nil, &PermissionError{Permission: "Screenshot", Detail: "the desktop's confirmation was declined or cancelled"}
	}
	if r.Code != 0 {
		return nil, fmt.Errorf("capture: the portal ended the screenshot request (code %d)", r.Code)
	}
	uri, _ := r.Results["uri"].Value.(string)
	return readScreenshot(uri)
}

// readScreenshot reads the PNG the portal wrote and deletes it.
func readScreenshot(uri string) (*Image, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return nil, fmt.Errorf("capture: the portal returned %q, not a file URI", uri)
	}
	f, err := os.Open(u.Path)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxScreenshotFile+1))
	f.Close()
	os.Remove(u.Path)
	if err != nil {
		return nil, err
	}
	if len(data) > maxScreenshotFile {
		return nil, errors.New("capture: the portal's screenshot file is too large")
	}
	return decodePNG(data)
}

func decodePNG(data []byte) (*Image, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("capture: the portal's screenshot is not a PNG: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 1<<15 || cfg.Height > 1<<15 || cfg.Width*cfg.Height > maxPixels {
		return nil, fmt.Errorf("capture: the screenshot's size %dx%d is out of range", cfg.Width, cfg.Height)
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("capture: the portal's screenshot is damaged: %w", err)
	}
	rgba := image.NewRGBA(src.Bounds())
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
	img := &Image{Width: cfg.Width, Height: cfg.Height, Pix: make([]byte, cfg.Width*cfg.Height*4)}
	for i := 0; i+3 < len(rgba.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = rgba.Pix[i+2], rgba.Pix[i+1], rgba.Pix[i], 255
	}
	return img, nil
}
