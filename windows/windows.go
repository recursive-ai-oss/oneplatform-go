// Package windows holds the Windows-only extras of oneplatform: what a program
// can do about the foreground rule and the parent console. On other systems
// every function reports false, so portable code may call them freely.
package windows

// AllowForeground lets the process with the given id bring a window to the
// foreground; pid -1 allows any process. Windows grants this only from a
// process that holds the foreground right itself (it received the last input
// event, or is the foreground process); it reports whether Windows accepted
// the call. Call it from the foreground process before launching or
// signalling a program that must then show a window.
func AllowForeground(pid int) bool { return allowForeground(pid) }

// AttachParentConsole attaches the process to the console of its parent, so
// a program built for the GUI subsystem can write to the terminal that started
// it. It reports whether a console was attached; with no parent console, or
// when the process already has one, it returns false and changes nothing.
// Standard streams the parent redirected are left as they are.
func AttachParentConsole() bool { return attachParentConsole() }

// PackageIdentity reports the package identity of the running process: its
// full package name and family name. Windows gives an identity to a packaged
// application, or to an unpackaged one registered with an external location;
// only such a process can read its toast notification setting or show toast
// buttons. It reports false on an unpackaged process and on every other
// operating system.
func PackageIdentity() (fullName, familyName string, ok bool) { return packageIdentity() }
