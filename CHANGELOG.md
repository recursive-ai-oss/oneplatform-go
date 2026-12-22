# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## Unreleased

### Added

- A macOS backend (AppKit, on Apple silicon and Intel) without cgo: windows,
  input, input methods, the pasteboard and pixel presentation. A window's native
  handle is its CAMetalLayer.
- Desktop services on macOS (`shell.OpenMac`): the menu bar, popup menus,
  status items with native menus, open and save panels, user notifications
  (from an application bundle), global hotkeys, opening addresses and being
  asked to open them, screenshots of a rectangle, and start at login (a login
  item from an application bundle, else a launch agent).
  `Window.SetMenuBar` works on macOS too.
- System-wide input and display capture on macOS, in `input` and `capture`.
- `Window.SetBadgeCount` and `Window.SetTaskbarProgress`, on the macOS Dock
  tile; other systems answer `ErrUnsupported`.
- Accessibility on macOS: `Window.Accessibility` serves the provider's tree
  through NSAccessibility, with roles, values, states, actions, text, tables,
  hit testing, notifications and announcements.
- `a11y.Bridge`, the interface `Window.Accessibility` now returns.
- `Clipboard.SetData` and `Clipboard.Data` for data of any media type, on
  macOS.
- Package `macos`, whose `Setenv` also reaches the C environment.
- `Window.SetResizeHandler`, which keeps a macOS window drawn while its edge is
  dragged.

### Fixed

- The headless backend's clipboard keeps its text: it was a new, empty
  clipboard at every use.
- On Wayland, a wake-up from another goroutine arriving just as a short event
  loop timeout expired could end the loop with a "context canceled" error. The
  wake-up and the timeout together are no longer an error; cancelling the
  caller's own context, or losing the compositor, is still reported.
