// Package shell provides the desktop services a native application expects
// from its desktop: a tray icon with a menu, notifications, file dialogs,
// global shortcuts, opening addresses, single-instance hand-over and autostart.
// Screenshots are in package capture.
//
// On Linux every service speaks D-Bus through [recursiveai.org/go/oneplatform/dbus]:
//
//   - the tray is a StatusNotifierItem with a com.canonical.dbusmenu menu,
//     registered with the StatusNotifierWatcher;
//   - notifications go through org.freedesktop.portal.Notification and fall
//     back to org.freedesktop.Notifications when the session has no portal;
//   - file dialogs, global shortcuts, screenshots and opening addresses are
//     the FileChooser, GlobalShortcuts and OpenURI portals;
//   - a single instance owns a bus name and receives the arguments of later
//     launches through org.freedesktop.Application.
//
// # Windows
//
// Windows has no session bus; [Open] returns a [Desktop] with the same
// services over the Win32 shell. The tray is a notification-area icon
// (Shell_NotifyIconW, version 4) with a native menu; notifications are balloons
// on that icon, or on a temporary one; file dialogs are IFileOpenDialog and
// IFileSaveDialog; global shortcuts are RegisterHotKey; addresses open with
// ShellExecuteExW; autostart is a value under the Run key; single instance
// uses [AcquireLocal] with a socket in the user's temporary folder. A native
// menu bar for a window is [recursiveai.org/go/oneplatform.Window.SetMenuBar].
//
// # macOS
//
// [Open] returns a [Desktop] over AppKit: status items with native menus, popup menus, the open and save panels, user notifications (from
// an application bundle), global hotkeys through Carbon, opening addresses and
// being asked to open them. Autostart is a
// login item for an application bundle and a launch agent otherwise, and single
// instance uses [AcquireLocal].
// AppKit belongs to the main thread, which must pump events (App.Events or App.Wait) for
// calls from other goroutines and for the user's actions to be delivered. That
// holds for a program that is only a tray icon too: run it in oneplatform.Run
// with oneplatform.WithAccessoryApp, range over App.Events, and read the shell's
// channels on other goroutines that hand what arrives back with App.Post.
// Waiting on a channel on the main goroutine stops the program. See the example
// of Desktop.NewTray.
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
// A program with a window keeps the goroutine of its
// [recursiveai.org/go/oneplatform.App] in the event loop. It calls what may
// wait (a dialog, [Desktop.Notify]) and reads the channels on goroutines of its
// own, which come back with App.Post; the examples show how.
//
// # Errors
//
// A service that is not on the bus is an [*UnavailableError] (matching
// [ErrUnavailable]) that names the service and what it needs. A dialog the
// user dismissed is [ErrCanceled]. Calls take a [context.Context]; cancelling
// it withdraws a pending portal request.
//
// # Application identity
//
// The portals attribute each request to an application id. A program started
// directly rather than from a desktop entry declares its id with
// [WithPortalApp] right at [Open].
package shell
