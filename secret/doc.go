// Package secret is a client for the freedesktop.org Secret Service API: the
// session keyring (GNOME Keyring, KWallet's compatibility service, KeePassXC)
// that stores passwords and tokens for a user, locked until the user unlocks
// it.
//
// It speaks the service's D-Bus interfaces over package dbus: a session whose
// values are encrypted with the specification's Diffie-Hellman exchange (plain
// where the service has none), the default collection, items searched by their
// attributes, and the unlock prompt the service shows when the collection is
// locked.
//
//	c, err := secret.Open(ctx)
//	if err != nil { ... }                // errors.Is(err, secret.ErrUnavailable): no keyring
//	defer c.Close()
//	attrs := map[string]string{"app": "example", "user": "ada"}
//	err = c.Store(ctx, "Example token", attrs, []byte("s3cret"))
//	s, err := c.Lookup(ctx, attrs)       // s.Value is "s3cret"
//
// The [Client] works on Linux. Elsewhere [Open] fails with [ErrUnsupported].
//
// A program that only keeps its own small secrets uses [OpenVault] instead,
// which is the Secret Service on Linux, the Keychain on macOS and Credential
// Manager on Windows.
//
// A [Client] is safe for concurrent use.
package secret

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"errors"
	"fmt"
)

var (
	// ErrUnsupported is returned by [Open] on a system without the Secret
	// Service API (every system but Linux). It matches errors.ErrUnsupported.
	ErrUnsupported = fmt.Errorf("secret: not supported on this system: %w", errors.ErrUnsupported)
	// ErrUnavailable is returned when no Secret Service answers on the
	// session bus: no bus, or no keyring program running or activatable.
	ErrUnavailable = errs.Unsupported("secret: no secret store available")
	// ErrDenied is returned when the system refuses access to a secret
	// without the user having dismissed a prompt: a locked keychain that may
	// not ask, or an item another program owns.
	ErrDenied = errors.New("secret: access denied")
	// ErrTooLarge is returned by a [Vault] for a value over [MaxValueBytes].
	ErrTooLarge = errors.New("secret: value too large")
	// ErrNotFound is returned when no item has the given attributes.
	ErrNotFound = errors.New("secret: no matching item")
	// ErrDismissed is returned when the user dismissed the service's unlock
	// prompt, so the keyring stays locked.
	ErrDismissed = dismissed{}
	// ErrLocked is returned when an item is still locked after unlocking
	// was attempted.
	ErrLocked = errors.New("secret: item is locked")
	// ErrNoCollection is returned when the service has no default
	// collection and could not create one.
	ErrNoCollection = errors.New("secret: no default collection")
	// ErrAttributes is returned, before anything is sent, by a call that
	// would act on whatever item the service matched first, or on all of
	// them: no attributes, or only empty values.
	ErrAttributes = errors.New("secret: attributes that identify the item are required")
	// ErrClosed is returned by calls on a closed [Client].
	ErrClosed = errors.New("secret: client closed")
)

// dismissed is ErrDismissed: it also matches the one error every dismissed
// prompt of this module matches, shell.ErrCanceled.
type dismissed struct{}

func (dismissed) Error() string        { return "secret: unlock prompt dismissed" }
func (dismissed) Is(target error) bool { return target == errs.ErrCanceled }
