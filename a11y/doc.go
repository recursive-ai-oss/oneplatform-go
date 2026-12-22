// Package a11y is the platform-neutral accessibility model of OnePlatform.
//
// An application describes what a screen reader should see as a tree of
// [Node] values and serves it through a [Provider]. The provider is pulled on
// demand: a platform bridge asks for a node only when an assistive technology
// asks about it, so an application that nobody inspects builds nothing. When
// state changes, the application tells the bridge with a [Notification].
//
// The model carries every role of WAI-ARIA 1.2 that a desktop toolkit needs
// ([Role]), the state flags of the accessibility APIs ([States]) and the
// actions an assistive technology can request ([Action]). Each platform maps
// them onto its own API: package atspi does it for AT-SPI2 on Linux, following
// the mapping tables of WAI-ARIA Core-AAM 1.2.
//
// # Threading
//
// A bridge calls a Provider from its own goroutines on Linux and Windows, and
// on the main goroutine, while the application pumps events, on macOS.
// Provider implementations must therefore be safe for
// concurrent use, typically by guarding the tree with a mutex or serving a
// snapshot. [Notifier] methods are safe for concurrent use.
package a11y
