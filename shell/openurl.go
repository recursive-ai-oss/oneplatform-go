package shell

import (
	"context"
	"net/url"
	"strings"

	"recursiveai.org/go/oneplatform/dbus"
)

const openURIIface = "org.freedesktop.portal.OpenURI"

// ValidateURL reports whether address is one [Desktop.OpenURL] opens: an
// absolute http or https address with a host, or a mailto or tel address with
// something after the scheme. The scheme is case-insensitive. Other schemes
// (file, javascript, data, ftp, custom ones) are refused so that untrusted
// text cannot start an arbitrary handler.
func ValidateURL(address string) error {
	if address == "" || strings.TrimSpace(address) != address || strings.ContainsAny(address, " \t\r\n") {
		return ErrInvalidURL
	}
	u, err := url.Parse(address)
	if err != nil {
		return ErrInvalidURL
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Hostname() == "" || !strings.Contains(address, "://") {
			return ErrInvalidURL
		}
	case "mailto", "tel":
		if u.Opaque == "" && u.Path == "" {
			return ErrInvalidURL
		}
	default:
		return ErrInvalidURL
	}
	return nil
}

// OpenURL opens an http, https, mailto or tel address in the user's default
// handler through the OpenURI portal. An address [ValidateURL] refuses is
// [ErrInvalidURL] and nothing is sent; a session without the portal is an
// [*UnavailableError].
func (d *Desktop) OpenURL(ctx context.Context, address string) error {
	if d.native != nil {
		return d.native.OpenURL(ctx, address)
	}
	if err := ValidateURL(address); err != nil {
		return err
	}
	d.conn.RegisterPortalApp(ctx)
	_, err := d.conn.Call(ctx, dbus.NewMethodCall(portalService, portalPath, openURIIface, "OpenURI",
		"", address, map[string]dbus.Variant{}))
	return unavailable(err, openURIIface, portalService, "an OpenURI portal")
}
