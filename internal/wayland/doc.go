// Package wayland is a client for the Wayland display protocol written
// directly against the wire format: no libwayland, no cgo.
//
// Connect opens the compositor's socket, Conn.Registry lists the globals it
// offers, and Bind attaches typed proxies to them. Every interface of the
// vendored protocol files (wayland core, xdg-shell, xdg-decoration,
// fractional-scale, viewporter, text-input v3, linux-dmabuf, primary
// selection, cursor-shape, xdg-activation, xdg-foreign, pointer constraints, relative
// pointer, idle inhibit, ext-data-control, wlr-layer-shell and tablet v2) has
// a generated Go type: requests are methods, events are handlers set with
// On<Event>, enums are typed constants. Fixed-point values are Fixed, file
// descriptors are *os.File and travel as SCM_RIGHTS control data.
//
// The package is the low-level layer; windows, input routing and drawing are
// built on it elsewhere. It is Linux only.
//
// Threading: requests may be made from any goroutine. Events are delivered
// from Dispatch and Roundtrip on the calling goroutine, one caller at a time.
//
// The generated files come from the XML in the xml directory by
// tools/wlgen; run go generate to rebuild them.
package wayland
