//go:build linux && !android

package permission

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
)

const cameraIface = "org.freedesktop.portal.Camera"

var (
	// sandboxFile exists inside a Flatpak; tests name another.
	sandboxFile = "/.flatpak-info"
	// The camera portal has no query for what the user answered, so a grant
	// is remembered for as long as the program runs.
	cameraGranted atomic.Bool
)

func sandboxed() bool {
	_, err := os.Stat(sandboxFile)
	return err == nil
}

func check(ctx context.Context, k Kind) (Status, error) {
	if k != Camera || !sandboxed() {
		return Granted, nil
	}
	c, err := camera(ctx)
	if err != nil {
		return NotDetermined, err
	}
	c.Close()
	if cameraGranted.Load() {
		return Granted, nil
	}
	return NotDetermined, nil
}

func request(ctx context.Context, k Kind) (Status, error) {
	if k != Camera || !sandboxed() {
		return Granted, nil
	}
	c, err := camera(ctx)
	if err != nil {
		return NotDetermined, err
	}
	defer c.Close()
	r, err := portalreq.Do(ctx, c, cameraIface, "AccessCamera", nil, nil)
	if err != nil {
		if ctx.Err() != nil {
			return NotDetermined, ctx.Err()
		}
		return NotDetermined, fmt.Errorf("%w: the camera portal: %w", ErrUnavailable, err)
	}
	switch r.Code {
	case 0:
		cameraGranted.Store(true)
		return Granted, nil
	case 1:
		cameraGranted.Store(false)
		return Denied, nil
	}
	return NotDetermined, fmt.Errorf("%w: the camera portal ended the request", ErrUnavailable)
}

// camera connects to the portal and makes sure there is a camera to ask for.
func camera(ctx context.Context) (*dbus.Conn, error) {
	c, err := dbus.DialSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: no session bus: %w", ErrUnavailable, err)
	}
	var v dbus.Variant
	reply, err := c.Object(portalreq.Dest, portalreq.Path).Call(ctx, "org.freedesktop.DBus.Properties.Get", cameraIface, "IsCameraPresent")
	if err == nil {
		err = reply.Store(&v)
	}
	if present, _ := v.Value.(bool); err != nil || !present {
		c.Close()
		return nil, fmt.Errorf("%w: the camera portal offers no camera", ErrUnavailable)
	}
	return c, nil
}
