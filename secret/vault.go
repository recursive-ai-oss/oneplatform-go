package secret

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxValueBytes bounds a value a [Vault] stores.
const MaxValueBytes = 1 << 20

// ErrInvalidName is returned for a service or account that is empty, holds a
// NUL or is not UTF-8.
var ErrInvalidName = errors.New("secret: a service and an account are non-empty UTF-8 without NUL")

// Vault keeps a program's secrets, each named by a service and an account, in
// the system's store: the Secret Service on Linux, the Keychain on macOS,
// Credential Manager on Windows (at most 2560 bytes a value). Its
// calls block while the system asks the user to unlock the store, so do not
// make them on the UI thread. It is safe for concurrent use.
//
// Its errors are [ErrNotFound]; [ErrDismissed] when the user cancelled the
// system's prompt; [ErrDenied] or [ErrLocked] when access was refused;
// [ErrUnavailable] when there is no store to use.
type Vault interface {
	// Set stores value, replacing any earlier one. An empty value is a value
	// like any other: it replaces the old one and Get returns it, empty. Use
	// Delete to remove a secret. A Set that fails leaves the old value.
	Set(ctx context.Context, service, account string, value []byte) error
	// Get returns the value.
	Get(ctx context.Context, service, account string) ([]byte, error)
	// Delete removes the secret and reports whether there was one.
	Delete(ctx context.Context, service, account string) (bool, error)
	// Close releases the store.
	Close() error
}

// VaultOption configures [OpenVault].
type VaultOption func(*vaultConfig)

type vaultConfig struct{ keychain string }

// WithKeychainFile keeps the secrets in the given macOS keychain file instead
// of the user's default keychain; the file must exist. Other systems ignore it.
func WithKeychainFile(path string) VaultOption {
	return func(c *vaultConfig) { c.keychain = path }
}

// OpenVault opens the system's secret store. It fails with [ErrUnavailable]
// when there is none to use and [ErrUnsupported] on a system this package has
// no store for.
func OpenVault(ctx context.Context, opts ...VaultOption) (Vault, error) {
	var c vaultConfig
	for _, o := range opts {
		o(&c)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return openVault(ctx, c)
}

func checkNames(service, account string) error {
	for _, s := range []string{service, account} {
		if s == "" || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
			return ErrInvalidName
		}
	}
	return nil
}

func checkValue(value []byte) error {
	if len(value) > MaxValueBytes {
		return fmt.Errorf("%w: %d bytes", ErrTooLarge, len(value))
	}
	return nil
}

// Available reports whether the system's secret store can be opened.
func Available(ctx context.Context) bool {
	v, err := OpenVault(ctx)
	if err != nil {
		return false
	}
	_ = v.Close()
	return true
}
