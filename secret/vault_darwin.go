//go:build darwin && !ios && (amd64 || arm64)

package secret

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// OSStatus values (SecBase.h).
const (
	errUserCanceled          = -128
	errNotAvailable          = -25291
	errAuthFailed            = -25293
	errNoSuchKeychain        = -25294
	errDuplicateItem         = -25299
	errItemNotFound          = -25300
	errNoDefaultKeychain     = -25307
	errInteractionNotAllowed = -25308
	errInteractionRequired   = -25315
	errMissingEntitlement    = -34018
)

func statusError(status int32) error {
	switch status {
	case 0:
		return nil
	case errItemNotFound:
		return ErrNotFound
	case errUserCanceled:
		return ErrDismissed
	case errAuthFailed, errInteractionNotAllowed, errInteractionRequired:
		return fmt.Errorf("%w (OSStatus %d)", ErrDenied, status)
	case errNotAvailable, errNoSuchKeychain, errNoDefaultKeychain, errMissingEntitlement:
		return fmt.Errorf("%w (OSStatus %d)", ErrUnavailable, status)
	}
	return fmt.Errorf("secret: Keychain error %d", status)
}

// keychainVault keeps generic passwords (Security, SecItem.h).
type keychainVault struct {
	keychain uintptr // SecKeychainRef of a keychain file, 0 for the default
}

func openVault(_ context.Context, c vaultConfig) (Vault, error) {
	if err := ns.LoadFramework("Security"); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	v := &keychainVault{}
	if c.keychain == "" {
		return v, nil
	}
	// SecKeychainOpen accepts a file that is not there.
	if _, err := os.Stat(c.keychain); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var status int32
	out := make([]byte, 8) // SecKeychainRef *
	ns.Buffer(append([]byte(c.keychain), 0), func(path uintptr) {
		ns.Buffer(out, func(p uintptr) {
			status = int32(ns.Func("SecKeychainOpen", []uintptr{path, p}))
		})
	})
	if err := statusError(status); err != nil {
		return nil, err
	}
	v.keychain = uintptr(binary.LittleEndian.Uint64(out))
	return v, nil
}

func (v *keychainVault) Close() error {
	ns.CFRelease(v.keychain)
	v.keychain = 0
	return nil
}

func set(d ns.ID, key string, value ns.ID) {
	ns.Send(d, "setObject:forKey:", value, ns.Constant(key))
}

// dictionary returns a mutable dictionary in the current autorelease pool.
func dictionary() ns.ID { return ns.Send(ns.Class("NSMutableDictionary"), "dictionary") }

// query names the item; in searches v's keychain file when it has one.
func (v *keychainVault) query(service, account string) ns.ID {
	d := dictionary()
	set(d, "kSecClass", ns.Constant("kSecClassGenericPassword"))
	set(d, "kSecAttrService", ns.String(service))
	set(d, "kSecAttrAccount", ns.String(account))
	if v.keychain != 0 {
		set(d, "kSecMatchSearchList", ns.Array(v.keychain))
	}
	return d
}

func (v *keychainVault) Set(ctx context.Context, service, account string, value []byte) error {
	if err := checkNames(service, account); err != nil {
		return err
	}
	if err := checkValue(value); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var status int32
	ns.Pool(func() {
		data := valueData(value)
		change := dictionary()
		set(change, "kSecValueData", data)
		status = int32(ns.Func("SecItemUpdate", []uintptr{v.query(service, account), change}))
		if status != errItemNotFound {
			return
		}
		status = v.add(service, account, data)
		// Another writer added it in between.
		if status == errDuplicateItem {
			status = int32(ns.Func("SecItemUpdate", []uintptr{v.query(service, account), change}))
		}
	})
	return statusError(status)
}

// valueData is value as an NSData whose bytes pointer is never nil.
// SecItemUpdate answers success to data with a nil pointer, which is what an
// empty NSData has, and keeps the old value.
func valueData(value []byte) ns.ID {
	if len(value) == 0 {
		return ns.Send(ns.Class("NSMutableData"), "dataWithLength:", 0)
	}
	return ns.Data(value)
}

// add makes a new item; call it in an autorelease pool.
func (v *keychainVault) add(service, account string, data ns.ID) int32 {
	item := dictionary()
	set(item, "kSecClass", ns.Constant("kSecClassGenericPassword"))
	set(item, "kSecAttrService", ns.String(service))
	set(item, "kSecAttrAccount", ns.String(account))
	set(item, "kSecValueData", data)
	if v.keychain != 0 {
		set(item, "kSecUseKeychain", v.keychain)
	}
	return int32(ns.Func("SecItemAdd", []uintptr{item, 0}))
}

func (v *keychainVault) Get(ctx context.Context, service, account string) (value []byte, err error) {
	if err := checkNames(service, account); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ns.Pool(func() {
		q := v.query(service, account)
		set(q, "kSecReturnData", ns.Constant("kCFBooleanTrue"))
		set(q, "kSecMatchLimit", ns.Constant("kSecMatchLimitOne"))
		out := make([]byte, 8) // CFTypeRef *
		var status int32
		ns.Buffer(out, func(p uintptr) {
			status = int32(ns.Func("SecItemCopyMatching", []uintptr{q, p}))
		})
		if err = statusError(status); err != nil {
			return
		}
		data := ns.ID(binary.LittleEndian.Uint64(out))
		defer ns.CFRelease(data)
		if value, err = ns.GoBytes(data, MaxValueBytes); err != nil {
			err = fmt.Errorf("%w: %v", ErrTooLarge, err)
		} else if value == nil {
			value = []byte{}
		}
	})
	return value, err
}

func (v *keychainVault) Delete(ctx context.Context, service, account string) (bool, error) {
	if err := checkNames(service, account); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var status int32
	ns.Pool(func() {
		status = int32(ns.Func("SecItemDelete", []uintptr{v.query(service, account)}))
	})
	if status == errItemNotFound {
		return false, nil
	}
	return status == 0, statusError(status)
}
