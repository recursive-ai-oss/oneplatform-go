# oneplatform documentation

Native windows, input, the desktop shell and media for Go, with no cgo. Start with [getting started](getting-started.md). The API reference is on [pkg.go.dev](https://pkg.go.dev/recursiveai.org/go/oneplatform).

## Windows and drawing

- [The event loop and threads](event-loop.md)
- [Windows](windows.md): options, popups, overlays, transparency
- [Drawing](drawing.md): pixels and GPU surfaces
- [Appearance and region](appearance.md)

## Input

- [Keyboard and text](keyboard-and-text.md)
- [Pointer, touch and cursors](pointer-and-touch.md)
- [Gamepads and input actions](gamepads-and-actions.md)
- [Clipboard](clipboard.md)
- [Drag and drop](drag-and-drop.md)
- [Autofill](autofill.md)

## The desktop

- [Menus](menus.md)
- [Tray icon and notifications](tray-and-notifications.md)
- [File and colour dialogs](dialogs.md)
- [Printing](printing.md)
- [Application integration](app-integration.md): single instance, autostart, links, file types
- [Permissions](app-integration.md#permissions): camera, microphone, location, notifications
- [Global hotkeys](hotkeys.md)
- [Screenshots and displays](screenshots.md)
- [Sending input to other programs](system-input.md)
- [Sharing](share.md)

## Services and media

- [Sound and media files](audio-and-media.md)
- [Text to speech](speech.md)
- [Spell checking](spelling.md)
- [Secrets, presence and cryptography](secrets-and-security.md)
- [Power, location and network](power-location-network.md)
- [Accessibility](accessibility.md)

## Systems and tools

- [Linux](linux.md)
- [Windows and macOS](windows-and-macos.md)
- [Browser](browser.md)
- [D-Bus](dbus.md)
- [Testing without a screen](testing.md)

## Platforms

What is missing on a system returns an error matching `errors.ErrUnsupported` or a typed error that names what is needed, unless the page says otherwise.

| | Linux (Wayland) | Linux (X11) | Windows | macOS | Browser | Phones |
|---|---|---|---|---|---|---|
| Windows, pixels | yes | yes | yes | yes | one canvas | not in this release |
| GPU frames | dma-buf | dma-buf (DRI3) | window handle | window handle | canvas | not in this release |
| Keyboard, pointer, touch | yes | yes | yes | yes | yes | not in this release |
| Input methods | yes | Compose keys only | yes | yes | yes | not in this release |
| Gamepads | yes | yes | yes | yes | yes | not in this release |
| Clipboard | yes | yes | yes | yes | limited | not in this release |
| Drag and drop | yes | yes | yes | yes | drops only | not in this release |
| System context menus | no | no | yes | yes | no | not in this release |
| System menu bar | where the desktop has one | where the desktop has one | yes | yes | no | not in this release |
| Permission status and request | granted; Flatpak camera portal | granted; Flatpak camera portal | privacy switches | asks the user | granted | not in this release |
| Tray, notifications | yes | yes | yes | yes | no | not in this release |
| File dialogs, printing | portal | portal | yes | yes | no | not in this release |
| Global hotkeys | portal | portal | yes | yes | no | not in this release |
| Screenshots | portal | yes | yes | yes | no | not in this release |
| Keep above | KWin only | most window managers | yes | yes | no | not in this release |
| Overlays | `wlr-layer-shell` | yes | yes | yes | no | not in this release |
| Accessibility | AT-SPI2 | AT-SPI2 | UI Automation | NSAccessibility | no | not in this release |
| Sound output | yes | yes | yes | yes | no | not in this release |
| Text to speech | yes | yes | yes | yes | no | not in this release |
| Spell checking | Hunspell | Hunspell | yes | yes | no | not in this release |
| Secrets | yes | yes | yes | yes | no | not in this release |
| Share | no | no | yes | yes | no | not in this release |
| Location | yes | yes | no | yes | no | not in this release |
| Presence check | no | no | no | yes | no | not in this release |

Builds for amd64 and arm64 need Go 1.24 or later.
