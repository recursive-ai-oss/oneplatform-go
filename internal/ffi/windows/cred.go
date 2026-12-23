//go:build windows

package windows

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

// Credential Manager (wincred.h).
const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2
	// CredMaxBlob is CRED_MAX_CREDENTIAL_BLOB_SIZE, the most a credential holds.
	CredMaxBlob = 5 * 512
	// CredMaxTarget is CRED_MAX_GENERIC_TARGET_NAME_LENGTH, in UTF-16 units.
	CredMaxTarget = 32767
	// credMaxUser is CRED_MAX_USERNAME_LENGTH.
	credMaxUser = 513
)

// Errors of the credential functions (winerror.h).
const (
	ErrorNotFound           = syscall.Errno(1168)
	ErrorNoSuchLogonSession = syscall.Errno(1312) // the logon has no credential set
)

var (
	pCredWrite  = lazy(advapi32, "CredWriteW")
	pCredRead   = lazy(advapi32, "CredReadW")
	pCredDelete = lazy(advapi32, "CredDeleteW")
	pCredFree   = lazy(advapi32, "CredFree")
)

// credential is CREDENTIALW.
type credential struct {
	Flags, Type        uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        [2]uint32 // FILETIME
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

func credError(name string, errno syscall.Errno) error {
	if errno == 0 {
		return errors.New("windows: " + name + " failed")
	}
	return fmt.Errorf("windows: %s: %w", name, errno)
}

// CredWrite stores or replaces the generic credential named target, kept on
// this machine (https://learn.microsoft.com/windows/win32/api/wincred/nf-wincred-credwritew).
// A failed call leaves what was there.
func CredWrite(target, user string, blob []byte) error {
	return oneAtATime(func() error { return credWrite(target, user, blob) })
}

func credWrite(target, user string, blob []byte) error {
	if len(blob) > CredMaxBlob {
		return errors.New("windows: credential too large")
	}
	c := &credential{Type: credTypeGeneric, TargetName: &UTF16(target)[0],
		CredentialBlobSize: uint32(len(blob)), Persist: credPersistLocalMachine}
	if len(blob) > 0 {
		c.CredentialBlob = &blob[0]
	}
	// The user name is only shown to the person; a longer one is left out.
	if u := UTF16(user); len(u) <= credMaxUser {
		c.UserName = &u[0]
	}
	r, errno := pCredWrite.invoke(ref(c), val(0))
	if r == 0 {
		return credError("CredWriteW", errno)
	}
	return nil
}

// CredRead returns a copy of the blob of the generic credential named target
// (https://learn.microsoft.com/windows/win32/api/wincred/nf-wincred-credreadw).
func CredRead(target string) (value []byte, err error) {
	err = oneAtATime(func() (err error) {
		value, err = credRead(target)
		return err
	})
	return value, err
}

func credRead(target string) ([]byte, error) {
	name := UTF16(target)
	out := new(uintptr)
	r, errno := pCredRead.invoke(elems(name), val(credTypeGeneric), val(0), ref(out))
	if r == 0 || *out == 0 {
		return nil, credError("CredReadW", errno)
	}
	defer pCredFree.Call(*out)
	c := Load[credential](*out)
	if c.CredentialBlobSize > CredMaxBlob {
		return nil, fmt.Errorf("windows: CredReadW: a blob of %d bytes", c.CredentialBlobSize)
	}
	value := []byte{}
	if c.CredentialBlobSize > 0 && c.CredentialBlob != nil {
		value = append(value, OSBytes(Load[uintptr](*out+unsafe.Offsetof(c.CredentialBlob)), int(c.CredentialBlobSize))...)
	}
	return value, nil
}

// CredDelete removes the generic credential named target
// (https://learn.microsoft.com/windows/win32/api/wincred/nf-wincred-creddeletew).
func CredDelete(target string) error {
	return oneAtATime(func() error { return credDelete(target) })
}

func credDelete(target string) error {
	name := UTF16(target)
	r, errno := pCredDelete.invoke(elems(name), val(credTypeGeneric), val(0))
	if r == 0 {
		return credError("CredDeleteW", errno)
	}
	return nil
}
