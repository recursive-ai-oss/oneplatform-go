package secret_test

import (
	"testing"

	"recursiveai.org/go/oneplatform/secret"
)

func TestVaultEmptyValue(t *testing.T) {
	addr, _ := startBus(t)
	startFake(t, addr, false)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	v, err := secret.OpenVault(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	for _, value := range [][]byte{{}, []byte("old"), {}, []byte("new"), nil} {
		if err := v.Set(testCtx(t), "service", "account", value); err != nil {
			t.Fatal(err)
		}
		if got, err := v.Get(testCtx(t), "service", "account"); err != nil || string(got) != string(value) {
			t.Fatalf("stored %q, read %q, %v", value, got, err)
		}
	}
}
