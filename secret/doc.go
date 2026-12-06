// Package secret is a client for the freedesktop.org Secret Service API: the
// session keyring (GNOME Keyring, KWallet's compatibility service, KeePassXC)
// that stores passwords and tokens for a user, locked until the user unlocks
// it.
//
// It speaks the service's D-Bus interfaces over package dbus: a plain
// (unencrypted) session, the default collection, items searched by their
// attributes, and the unlock prompt the service shows when the collection is
// locked. The session bus is a local socket the user's own processes share, as
// the specification's "plain" transfer assumes.
//
//	c, err := secret.Open(ctx)
//	if err != nil { ... }                // errors.Is(err, secret.ErrUnavailable): no keyring
//	defer c.Close()
//	attrs := map[string]string{"app": "example", "user": "ada"}
//	err = c.Store(ctx, "Example token", attrs, []byte("s3cret"))
//	s, err := c.Lookup(ctx, attrs)       // s.Value is "s3cret"
//
// The package works on Linux. Elsewhere [Open] fails with [ErrUnsupported]
// (the platform's own keychain is a different API).
//
// A [Client] is safe for concurrent use.
package secret

import (
	"errors"
	"fmt"
)

var (
	// ErrUnsupported is returned by [Open] on a system without the Secret
	// Service API (every system but Linux). It matches errors.ErrUnsupported.
	ErrUnsupported = fmt.Errorf("secret: not supported on this system: %w", errors.ErrUnsupported)
	// ErrUnavailable is returned when no Secret Service answers on the
	// session bus: no bus, or no keyring program running or activatable.
	ErrUnavailable = errors.New("secret: no secret service on the session bus")
	// ErrNotFound is returned when no item has the given attributes.
	ErrNotFound = errors.New("secret: no matching item")
	// ErrDismissed is returned when the user dismissed the service's unlock
	// prompt, so the keyring stays locked.
	ErrDismissed = errors.New("secret: unlock prompt dismissed")
	// ErrLocked is returned when an item is still locked after unlocking
	// was attempted.
	ErrLocked = errors.New("secret: item is locked")
	// ErrNoCollection is returned when the service has no default
	// collection and could not create one.
	ErrNoCollection = errors.New("secret: no default collection")
	// ErrClosed is returned by calls on a closed [Client].
	ErrClosed = errors.New("secret: client closed")
)
