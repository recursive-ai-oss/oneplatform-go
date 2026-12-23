# Secrets, presence and cryptography

## Keeping a secret

```go
package main

import (
	"context"
	"errors"
	"log"

	"recursiveai.org/go/oneplatform/secret"
)

func main() {
	ctx := context.Background()
	vault, err := secret.OpenVault(ctx)
	if err != nil {
		log.Fatal(err) // errors.Is(err, secret.ErrUnavailable): no keyring
	}
	defer vault.Close()

	token, err := vault.Get(ctx, "org.example.App", "ada")
	if errors.Is(err, secret.ErrNotFound) {
		token = []byte("fetch a new one")
		err = vault.Set(ctx, "org.example.App", "ada", token)
	}
	if err != nil {
		log.Fatal(err)
	}
}
```

The store is the Secret Service on Linux, the Keychain on macOS and Credential Manager on Windows (at most 2560 bytes a value). A browser has none. Calls may wait while the user unlocks the store, so keep them off the app's goroutine. `secret.Open` is the lower-level Secret Service client for Linux, with attributes and search.

## Is it really you?

```go
package app

import (
	"context"

	"recursiveai.org/go/oneplatform/presence"
)

// unlock asks for the system's own check, and reports false where there is
// none so that the program can ask for its password.
func unlock(ctx context.Context) (bool, error) {
	r, err := presence.Confirm(ctx, "show your saved passwords", presence.Options{DeviceCredential: true})
	return r == presence.Confirmed, err
}
```

Only macOS has the prompt here (Touch ID or the password). Linux and Windows answer `NotAvailable`.

## Cryptography

```go
package app

import "recursiveai.org/go/oneplatform/security"

func sign(key, message []byte) ([]byte, error) {
	return security.HMAC(security.SHA256, key, message)
}
```

Package `security` is a small layer over Go's standard library: random bytes, SHA digests and HMAC, AES, ECDSA P-256 and RSA signatures, with fixed encodings. AES here does not authenticate.
