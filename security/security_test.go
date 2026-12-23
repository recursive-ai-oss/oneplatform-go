package security_test

import (
	"encoding/hex"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform/security"
)

func ExampleHash() {
	sum, _ := security.Hash(security.SHA256, []byte("abc"))
	fmt.Println(hex.EncodeToString(sum[:8]))
	// Output: ba7816bf8f01cfea
}

func FuzzAESRoundTrip(f *testing.F) {
	f.Add([]byte("sample"), []byte("garbage garbage!"))
	f.Fuzz(func(t *testing.T, plain, junk []byte) {
		key, iv := make([]byte, 32), make([]byte, 16)
		sealed, err := security.EncryptAES(security.CBC, security.PKCS7, key, iv, plain)
		if err != nil {
			t.Fatal(err)
		}
		got, err := security.DecryptAES(security.CBC, security.PKCS7, key, iv, sealed)
		if err != nil || string(got) != string(plain) {
			t.Fatalf("%q, %v", got, err)
		}
		if _, err := security.DecryptAES(security.CBC, security.PKCS7, key, iv, junk); err != nil && !errors.Is(err, security.ErrCrypto) {
			t.Fatal(err)
		}
	})
}
