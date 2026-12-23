package secret_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/secret"
)

// The test's credentials have a service name of their own run and are deleted.
func TestCredentialManager(t *testing.T) {
	ctx := context.Background()
	v, err := secret.OpenVault(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	service := fmt.Sprintf("oneplatform-test/%d-%d", os.Getpid(), time.Now().UnixNano())
	accounts := []string{"åsa 🔑", "Åsa 🔑"}
	t.Cleanup(func() {
		for _, a := range accounts {
			v.Delete(ctx, service, a)
		}
	})
	account := accounts[0]
	if _, err := v.Get(ctx, service, account); !errors.Is(err, secret.ErrNotFound) {
		t.Fatal("get before set:", err)
	}
	for _, value := range [][]byte{{}, []byte("first"), {0, 1, 0, 255}, {}, bytes.Repeat([]byte{7}, 2560), nil, []byte("kept")} {
		if err := v.Set(ctx, service, account, value); err != nil {
			t.Fatal("set:", err)
		}
		if got, err := v.Get(ctx, service, account); err != nil || !bytes.Equal(got, value) {
			t.Fatalf("stored %d bytes, read %v, %v", len(value), got, err)
		}
	}
	err = v.Set(ctx, service, account, make([]byte, 2561))
	if !errors.Is(err, secret.ErrTooLarge) || !strings.Contains(err.Error(), "2560") {
		t.Fatal("too large:", err)
	}
	// Another secret, though Credential Manager ignores case.
	if err := v.Set(ctx, service, accounts[1], []byte("other")); err != nil {
		t.Fatal(err)
	}
	if got, err := v.Get(ctx, service, account); err != nil || string(got) != "kept" {
		t.Fatalf("first account: %q %v", got, err)
	}
	if had, err := v.Delete(ctx, service, account); !had || err != nil {
		t.Fatal("delete:", had, err)
	}
	if had, err := v.Delete(ctx, service, account); had || err != nil {
		t.Fatal("delete again:", had, err)
	}
	if got, err := v.Get(ctx, service, accounts[1]); err != nil || string(got) != "other" {
		t.Fatalf("second account: %q %v", got, err)
	}
}
