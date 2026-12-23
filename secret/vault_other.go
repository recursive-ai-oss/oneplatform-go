//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package secret

import (
	"context"
	"errors"
)

// serviceVault is a Vault over the Secret Service.
type serviceVault struct{ c *Client }

func openVault(ctx context.Context, _ vaultConfig) (Vault, error) {
	c, err := Open(ctx)
	if err != nil {
		return nil, err
	}
	return serviceVault{c}, nil
}

func attributes(service, account string) map[string]string {
	return map[string]string{"service": service, "account": account}
}

func (v serviceVault) Set(ctx context.Context, service, account string, value []byte) error {
	if err := checkNames(service, account); err != nil {
		return err
	}
	if err := checkValue(value); err != nil {
		return err
	}
	_, err := v.c.Store(ctx, service+" ("+account+")", attributes(service, account), value, WithReplace(true))
	return err
}

func (v serviceVault) Get(ctx context.Context, service, account string) ([]byte, error) {
	if err := checkNames(service, account); err != nil {
		return nil, err
	}
	s, err := v.c.Lookup(ctx, attributes(service, account))
	if err != nil {
		return nil, err
	}
	return s.Value, nil
}

func (v serviceVault) Delete(ctx context.Context, service, account string) (bool, error) {
	if err := checkNames(service, account); err != nil {
		return false, err
	}
	n, err := v.c.Delete(ctx, attributes(service, account))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return n > 0, err
}

func (v serviceVault) Close() error { return v.c.Close() }
