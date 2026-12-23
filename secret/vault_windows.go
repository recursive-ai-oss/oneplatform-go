package secret

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf16"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// credentialVault keeps generic credentials in Credential Manager.
type credentialVault struct{}

func openVault(context.Context, vaultConfig) (Vault, error) { return credentialVault{}, nil }

// target checks a call's names and context and returns the credential's name.
func target(ctx context.Context, service, account string) (string, error) {
	if err := checkNames(service, account); err != nil {
		return "", err
	}
	name := targetName(service, account)
	if len(utf16.Encode([]rune(name))) > w32.CredMaxTarget {
		return "", fmt.Errorf("%w: longer than Credential Manager takes", ErrInvalidName)
	}
	return name, ctx.Err()
}

func credentialError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, w32.ErrorNotFound):
		return ErrNotFound
	case errors.Is(err, w32.ErrorNoSuchLogonSession):
		// A network logon, for one, has no credential set.
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return fmt.Errorf("secret: %w", err)
}

func (credentialVault) Set(ctx context.Context, service, account string, value []byte) error {
	name, err := target(ctx, service, account)
	if err != nil {
		return err
	}
	if len(value) > w32.CredMaxBlob {
		return fmt.Errorf("%w: %d bytes, Credential Manager holds %d", ErrTooLarge, len(value), w32.CredMaxBlob)
	}
	return credentialError(w32.CredWrite(name, account, value))
}

func (credentialVault) Get(ctx context.Context, service, account string) ([]byte, error) {
	name, err := target(ctx, service, account)
	if err != nil {
		return nil, err
	}
	value, err := w32.CredRead(name)
	if err != nil {
		return nil, credentialError(err)
	}
	return value, nil
}

func (credentialVault) Delete(ctx context.Context, service, account string) (bool, error) {
	name, err := target(ctx, service, account)
	if err != nil {
		return false, err
	}
	err = credentialError(w32.CredDelete(name))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (credentialVault) Close() error { return nil }
