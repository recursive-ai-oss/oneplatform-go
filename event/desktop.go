package event

// ContextMenuRequested asks the program to open a context menu: a right button
// press, the Menu key or Shift+F10. X and Y are the pointer's place, or NaN
// for the keyboard: open the menu at the caret or the focused item. The event
// that caused it arrives first, unchanged.
type ContextMenuRequested struct {
	Target
	X, Y float32
}

// Kind returns "context-menu-requested".
func (ContextMenuRequested) Kind() string { return "context-menu-requested" }

// AppearanceChanged reports that the desktop's colour scheme, contrast or
// another appearance setting changed; read App.Appearance again.
type AppearanceChanged struct{ Target }

// Kind returns "appearance-changed".
func (AppearanceChanged) Kind() string { return "appearance-changed" }

// DisplaysChanged reports that a display was added, removed, moved, resized or
// rescaled; read App.Displays again.
type DisplaysChanged struct{ Target }

// Kind returns "displays-changed".
func (DisplaysChanged) Kind() string { return "displays-changed" }

// AppReopened is the user asking for a program that is already running: on
// macOS, a click on its Dock icon. A program that hid its windows shows one.
type AppReopened struct {
	Target
	// Visible is true when the program has a window on screen.
	Visible bool
}

// Kind returns "app-reopened".
func (AppReopened) Kind() string { return "app-reopened" }

// URLOpened is a link the system asked the application to open. The text comes
// from outside the program: treat it as untrusted.
type URLOpened struct {
	Target
	URL string
}

// Kind returns "url-opened".
func (URLOpened) Kind() string { return "url-opened" }

// DocumentOpened is a file the system asked the application to open.
type DocumentOpened struct {
	Target
	// Path is the file's absolute path.
	Path string
	// Name is the file's name without folders.
	Name string
}

// Kind returns "document-opened".
func (DocumentOpened) Kind() string { return "document-opened" }

// AutofillFill is a value the system's autofill or a password manager wrote
// into a field the program described; set it as if typed.
type AutofillFill struct {
	Target
	Field int
	Text  string
}

// Kind returns "autofill-fill".
func (AutofillFill) Kind() string { return "autofill-fill" }
