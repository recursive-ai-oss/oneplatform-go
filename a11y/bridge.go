package a11y

// Bridge is a window's connection to the platform's accessibility service:
// the AT-SPI2 bridge on Linux, UI Automation on Windows. Closing it
// disconnects the window; notifications raised after Close do nothing.
type Bridge interface {
	Notifier
	// Close disconnects the window from the accessibility service. It is
	// safe to call twice and returns the first error.
	Close() error
	// Err returns the error that ended the bridge, nil while it works.
	Err() error
}
