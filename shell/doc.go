// Package shell provides the desktop services a native application expects
// from its desktop: a tray icon with a menu, notifications, file dialogs,
// global shortcuts, screenshots, opening addresses, single-instance hand-over
// and autostart.
//
// On Linux every service speaks D-Bus through [recursiveai.org/go/oneplatform/dbus]:
//
//   - the tray is a StatusNotifierItem with a com.canonical.dbusmenu menu,
//     registered with the StatusNotifierWatcher;
//   - notifications go through org.freedesktop.portal.Notification and fall
//     back to org.freedesktop.Notifications when the session has no portal;
//   - file dialogs, global shortcuts, screenshots and opening addresses are
//     the FileChooser, GlobalShortcuts, Screenshot and OpenURI portals;
//   - a single instance owns a bus name and receives the arguments of later
//     launches through org.freedesktop.Application.
//
// # Two layers
//
// The services hang off a [Desktop], one connection to the session bus. A
// Desktop is safe for concurrent use. Events (tray activations, notification
// actions, shortcut presses) arrive on channels: each service has an Events
// method returning a channel that is closed when the service is closed. A
// channel buffers without bound, so a slow receiver never blocks the bus
// connection; a receiver that never reads holds the events in memory.
//
// # Errors
//
// A service that is not on the bus is an [*UnavailableError] (matching
// [ErrUnavailable]) that names the service and what it needs. A dialog the
// user dismissed is [ErrCancelled]. Calls take a [context.Context]; cancelling
// it withdraws a pending portal request.
//
// # Application identity
//
// The portals attribute each request to an application id. A program started
// directly rather than from a desktop entry declares its id with
// [WithPortalApp] right at [Open].
package shell
