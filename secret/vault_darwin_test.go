//go:build darwin && !ios && (amd64 || arm64)

package secret

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// newKeychain makes a keychain file of its own and forbids the system to ask
// anything, so the user's keychains are neither read nor written and no prompt
// can appear.
func newKeychain(t *testing.T) (path string, ref uintptr, password []byte) {
	t.Helper()
	// macOS may record a new keychain file in the user's settings, so the test
	// runs only when asked for.
	if os.Getenv("ONEPLATFORM_KEYCHAIN_TEST") == "" {
		t.Skip("set ONEPLATFORM_KEYCHAIN_TEST=1 to create a keychain file")
	}
	if err := ns.LoadFramework("Security"); err != nil {
		t.Fatal(err)
	}
	if s := int32(ns.Func("SecKeychainSetUserInteractionAllowed", []uintptr{0})); s != 0 {
		t.Fatal("cannot forbid prompts:", s)
	}
	beforeList, beforeDefault := keychainSettings(t)
	path = filepath.Join(t.TempDir(), "test.keychain")
	password = []byte("test")
	var status int32
	out := make([]byte, 8)
	ns.Buffer(append([]byte(path), 0), func(name uintptr) {
		ns.Buffer(password, func(pw uintptr) {
			ns.Buffer(out, func(p uintptr) {
				status = int32(ns.Func("SecKeychainCreate", []uintptr{name, uintptr(len(password)), pw, 0, 0, p}))
			})
		})
	})
	for i := 7; i >= 0; i-- {
		ref = ref<<8 | uintptr(out[i])
	}
	// Only whether something changed, and whether it is ours, is reported: the
	// other keychains are the user's business.
	unchanged := func(when string) {
		list, def := keychainSettings(t)
		sameList, sameDefault := slices.Equal(list, beforeList), def == beforeDefault
		listed := slices.ContainsFunc(list, func(p string) bool { return strings.Contains(p, "test.keychain") })
		t.Logf("%s: search list same %v, default same %v, ours listed %v, ours default %v",
			when, sameList, sameDefault, listed, strings.Contains(def, "test.keychain"))
		if !sameList || !sameDefault {
			t.Errorf("%s: the user's keychain settings differ", when)
		}
	}
	// Registered before anything can fail, so the file goes however far the
	// test gets.
	t.Cleanup(func() {
		if ref != 0 {
			if s := int32(ns.Func("SecKeychainDelete", []uintptr{ref})); s != 0 {
				t.Error("SecKeychainDelete:", s)
			}
			ns.CFRelease(ref)
		}
		unchanged("after delete")
	})
	if status != 0 || ref == 0 {
		t.Fatal("SecKeychainCreate:", status)
	}
	unchanged("after create")
	if t.Failed() {
		t.FailNow()
	}
	return path, ref, password
}

// keychainSettings reads the user's keychain search list and default keychain
// (empty when there is none). It changes nothing.
func keychainSettings(t *testing.T) (list []string, def string) {
	t.Helper()
	pathOf := func(ref uintptr) string {
		size, buf := make([]byte, 4), make([]byte, 4096)
		binary.LittleEndian.PutUint32(size, uint32(len(buf)))
		var status int32
		ns.Buffer(size, func(n uintptr) {
			ns.Buffer(buf, func(b uintptr) { status = int32(ns.Func("SecKeychainGetPath", []uintptr{ref, n, b})) })
		})
		l := binary.LittleEndian.Uint32(size)
		if status != 0 || l > uint32(len(buf)) {
			t.Fatal("SecKeychainGetPath:", status)
		}
		return string(buf[:l])
	}
	copyRef := func(function string) (uintptr, int32) {
		out := make([]byte, 8)
		var status int32
		ns.Buffer(out, func(p uintptr) { status = int32(ns.Func(function, []uintptr{p})) })
		return uintptr(binary.LittleEndian.Uint64(out)), status
	}
	array, status := copyRef("SecKeychainCopySearchList")
	if status != 0 || array == 0 {
		t.Fatal("SecKeychainCopySearchList:", status)
	}
	defer ns.CFRelease(array)
	for i := range ns.Func("CFArrayGetCount", []uintptr{array}) {
		list = append(list, pathOf(ns.Func("CFArrayGetValueAtIndex", []uintptr{array, i})))
	}
	switch keychain, status := copyRef("SecKeychainCopyDefault"); status {
	case 0:
		defer ns.CFRelease(keychain)
		def = pathOf(keychain)
	case errNoDefaultKeychain:
	default:
		t.Fatal("SecKeychainCopyDefault:", status)
	}
	return list, def
}

func TestKeychainFile(t *testing.T) {
	path, ref, password := newKeychain(t)
	ctx := context.Background()
	v, err := OpenVault(ctx, WithKeychainFile(path))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	const service, account = "org.example.vault-test", "åsa"
	if _, err := v.Get(ctx, service, account); !errors.Is(err, ErrNotFound) {
		t.Fatal("get before set:", err)
	}
	// An empty value replaces what was there, as the first value too.
	for _, value := range [][]byte{{}, []byte("first"), {0, 1, 0, 255}, {}, {}, []byte("again"), nil} {
		if err := v.Set(ctx, service, account, value); err != nil {
			t.Fatal("set:", err)
		}
		if got, err := v.Get(ctx, service, account); err != nil || !bytes.Equal(got, value) {
			t.Fatalf("get %v: %v %v", value, got, err)
		}
	}
	if err := v.Set(ctx, service, account, []byte("kept")); err != nil {
		t.Fatal(err)
	}
	// Locked and unable to ask: refused.
	ns.Func("SecKeychainLock", []uintptr{ref})
	if got, err := v.Get(ctx, service, account); !errors.Is(err, ErrDenied) {
		t.Fatalf("locked: %q %v", got, err)
	}
	var status int32
	ns.Buffer(password, func(pw uintptr) {
		status = int32(ns.Func("SecKeychainUnlock", []uintptr{ref, uintptr(len(password)), pw, 1}))
	})
	if status != 0 {
		t.Fatal("SecKeychainUnlock:", status)
	}
	if had, err := v.Delete(ctx, service, account); !had || err != nil {
		t.Fatal("delete:", had, err)
	}
	if had, err := v.Delete(ctx, service, account); had || err != nil {
		t.Fatal("delete again:", had, err)
	}
}

// An empty value has to reach the Keychain with a pointer; see valueData.
func TestEmptyValueData(t *testing.T) {
	if err := ns.LoadFramework("Security"); err != nil {
		t.Fatal(err)
	}
	ns.Pool(func() {
		for _, value := range [][]byte{nil, {}} {
			d := valueData(value)
			if ns.Send(d, "length") != 0 || ns.Send(d, "bytes") == 0 {
				t.Errorf("%v: length %d, pointer %#x", value, ns.Send(d, "length"), ns.Send(d, "bytes"))
			}
		}
	})
}

func TestStatusError(t *testing.T) {
	for status, want := range map[int32]error{errItemNotFound: ErrNotFound, errUserCanceled: ErrDismissed,
		errAuthFailed: ErrDenied, errInteractionNotAllowed: ErrDenied, errMissingEntitlement: ErrUnavailable} {
		if err := statusError(status); !errors.Is(err, want) {
			t.Errorf("%d: %v", status, err)
		}
	}
}

// The login keychain tests touch one item of their own in the user's default
// keychain: its service ends in a random part the caller chooses, and nothing
// else is listed or read. They never let the system ask anything.
const loginAccount = "oneplatform-test"

func loginService(t *testing.T, variable string) string {
	t.Helper()
	suffix := os.Getenv(variable)
	if suffix == "" {
		t.Skip("set " + variable + " to a random hex string to use the login keychain")
	}
	if !regexp.MustCompile(`^[0-9a-f]{16,64}$`).MatchString(suffix) {
		t.Fatal(variable + " is not 16 to 64 hex digits")
	}
	if err := ns.LoadFramework("Security"); err != nil {
		t.Fatal(err)
	}
	if s := int32(ns.Func("SecKeychainSetUserInteractionAllowed", []uintptr{0})); s != 0 {
		t.Fatal("cannot forbid prompts:", s)
	}
	return "org.recursiveai.oneplatform.test." + suffix
}

// requireLoginKeychain stops the test unless the default keychain is the
// user's login keychain and unlocked. It unlocks nothing.
func requireLoginKeychain(t *testing.T) {
	t.Helper()
	_, def := keychainSettings(t)
	directory := filepath.Join("/Users", os.Getenv("USER"), "Library", "Keychains")
	if name := filepath.Base(def); filepath.Dir(def) != directory || name != "login.keychain-db" && name != "login.keychain" {
		t.Fatal("STOP: the default keychain is not the login keychain")
	}
	out, status := make([]byte, 8), make([]byte, 4)
	var s int32
	ns.Buffer(out, func(p uintptr) { s = int32(ns.Func("SecKeychainCopyDefault", []uintptr{p})) })
	keychain := uintptr(binary.LittleEndian.Uint64(out))
	if s != 0 {
		t.Fatal("SecKeychainCopyDefault:", s)
	}
	defer ns.CFRelease(keychain)
	ns.Buffer(status, func(p uintptr) { s = int32(ns.Func("SecKeychainGetStatus", []uintptr{keychain, p})) })
	// kSecUnlockStateStatus is 1.
	if s != 0 || binary.LittleEndian.Uint32(status)&1 == 0 {
		t.Fatal("STOP: the login keychain is locked or its state unknown:", s)
	}
}

func TestLoginKeychain(t *testing.T) {
	service := loginService(t, "ONEPLATFORM_LOGIN_KEYCHAIN_TEST")
	beforeList, beforeDefault := keychainSettings(t)
	requireLoginKeychain(t)
	// From here on an item may exist, and the caller cleans up after a crash.
	t.Log("using the login keychain")
	t.Cleanup(func() {
		list, def := keychainSettings(t)
		sameList, sameDefault := slices.Equal(list, beforeList), def == beforeDefault
		t.Logf("after: search list same %v, default same %v", sameList, sameDefault)
		if !sameList || !sameDefault {
			t.Error("the user's keychain settings differ")
		}
	})
	ctx := context.Background()
	v, err := OpenVault(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if _, err := v.Get(ctx, service, loginAccount); !errors.Is(err, ErrNotFound) {
		t.Fatal("the item exists already:", err)
	}
	defer v.Delete(ctx, service, loginAccount)
	value := []byte("a value of the test")
	if err := v.Set(ctx, service, loginAccount, value); err != nil {
		t.Fatal("save:", err)
	}
	if got, err := v.Get(ctx, service, loginAccount); err != nil || !bytes.Equal(got, value) {
		t.Fatalf("read back: %q %v", got, err)
	}
	if had, err := v.Delete(ctx, service, loginAccount); !had || err != nil {
		t.Fatal("delete:", had, err)
	}
	if _, err := v.Get(ctx, service, loginAccount); !errors.Is(err, ErrNotFound) {
		t.Fatal("still there after delete:", err)
	}
	t.Log("saved, read back, deleted and gone")
}

// TestLoginKeychainCleanup deletes the one item TestLoginKeychain makes, for a
// run of it that ended halfway.
func TestLoginKeychainCleanup(t *testing.T) {
	service := loginService(t, "ONEPLATFORM_LOGIN_KEYCHAIN_CLEANUP")
	ctx := context.Background()
	v, err := OpenVault(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	had, err := v.Delete(ctx, service, loginAccount)
	if err != nil {
		t.Fatal("cleanup:", err)
	}
	if had {
		t.Log("cleanup: the item was left behind and is now deleted")
	} else {
		t.Log("cleanup: nothing was left")
	}
}
