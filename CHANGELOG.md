# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## Unreleased

### Added

- A macOS backend (AppKit, on Apple silicon and Intel) without cgo: windows,
  input, input methods, the pasteboard and pixel presentation. A window's native
  handle is its CAMetalLayer. The menu bar and shell services are not there yet.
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
