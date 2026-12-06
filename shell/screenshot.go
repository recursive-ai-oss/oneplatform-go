package shell

import (
	"context"

	"recursiveai.org/go/oneplatform/dbus"
)

const screenshotIface = "org.freedesktop.portal.Screenshot"

// ScreenshotOptions configures [Desktop.Screenshot].
type ScreenshotOptions struct {
	// Interactive lets the user choose what to capture and may show a
	// dialog; otherwise the whole screen is captured at once.
	Interactive bool
	// ParentWindow identifies the window the portal's dialogs belong to, in
	// the form [FileDialog.ParentWindow] describes.
	ParentWindow string
}

// Screenshot asks the portal for a screenshot and returns the file: URI of
// the image it saved. It returns [ErrCancelled] when the user declined and a
// [*PortalError] when the portal refused (for example, permission denied).
func (d *Desktop) Screenshot(ctx context.Context, o ScreenshotOptions) (uri string, err error) {
	opts := map[string]dbus.Variant{"interactive": bv(o.Interactive), "modal": bv(true)}
	res, err := d.portalRequest(ctx, screenshotIface, "Screenshot", opts, o.ParentWindow)
	if err != nil {
		return "", unavailable(err, screenshotIface, portalService, "a screenshot portal")
	}
	if err := responseError(screenshotIface, res.Code); err != nil {
		return "", err
	}
	if v, ok := res.Results["uri"]; ok {
		uri, _ = v.Value.(string)
	}
	return uri, nil
}
