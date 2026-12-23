package a11y

// Option configures the connection of a window to the accessibility service.
type Option func(*Settings)

// Settings is what the options of a connection say. A bridge starts from the
// zero value, which leaves every choice to it.
type Settings struct {
	// AppName is the application's accessible name; empty is the program's
	// file name. Only AT-SPI2 uses it.
	AppName string
	// Title is the accessible name of the window that holds the tree; empty is
	// the window's title. AT-SPI2 and UI Automation use it.
	Title string
	// OnActivation is called when assistive technology becomes wanted (true)
	// or unwanted (false). AT-SPI2 calls it each time, from a goroutine of its
	// own. UI Automation and NSAccessibility call it once, with true, when a
	// client first asks about the window, on the window's thread and before
	// the answer, so that a tree built in the handler is the one answered.
	OnActivation func(active bool)
	// AlwaysRegister registers with the service at once, without waiting for
	// the desktop to say assistive technology is wanted. It matters to
	// AT-SPI2 only.
	AlwaysRegister bool
}

// Apply returns the settings the options describe.
func Apply(opts ...Option) Settings {
	var s Settings
	for _, o := range opts {
		o(&s)
	}
	return s
}

// WithAppName sets [Settings.AppName].
func WithAppName(name string) Option { return func(s *Settings) { s.AppName = name } }

// WithTitle sets [Settings.Title].
func WithTitle(title string) Option { return func(s *Settings) { s.Title = title } }

// WithActivationHandler sets [Settings.OnActivation].
func WithActivationHandler(f func(active bool)) Option {
	return func(s *Settings) { s.OnActivation = f }
}

// WithAlwaysRegister sets [Settings.AlwaysRegister].
func WithAlwaysRegister(on bool) Option { return func(s *Settings) { s.AlwaysRegister = on } }
