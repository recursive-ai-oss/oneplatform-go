//go:build windows

package windows

import (
	"errors"
	"runtime"
	"sync"
)

// Credential Manager does not keep overlapping writes apart. Its documentation
// says nothing about concurrent use. In TestCredentialStoreControls, two
// goroutines each writing and reading back their own credential 1000 times got
// wrong answers (up to 2 each), also with the collector off, when no Go memory
// can be freed during a call; one writer got none, and neither did two writers
// that took these locks. Two writers handing it only system memory, and two
// processes without the lock, got none either in the runs made, which does not
// show that they cannot. So the calls are made one at a time, by a mutex in this process and by a named one among the
// processes of a user that use this package. Programs that do not take the
// mutex can still collide with them.

var (
	pCreateMutex         = lazy(kernel32, "CreateMutexW")
	pReleaseMutex        = lazy(kernel32, "ReleaseMutex")
	pWaitForSingleObject = lazy(kernel32, "WaitForSingleObject")
	pGetUserName         = lazy(advapi32, "GetUserNameW")
)

// errCredBusy reports that another process kept the credential mutex.
var errCredBusy = errors.New("windows: another process is holding the credential set")

var credLock sync.Mutex

// credMutex is the mutex shared by the user's processes, 0 when it cannot be
// had (another account of the same name made it first, or an elevated process
// whose object this one may not open).
var credMutex = sync.OnceValue(func() uintptr {
	var user [257]uint16
	n := uint32(len(user))
	if r, _ := pGetUserName.invoke(elems(user[:]), ref(&n)); r == 0 {
		return 0
	}
	name := UTF16(`Global\oneplatform-credentials-` + FromUTF16(user[:]))
	h, _ := pCreateMutex.invoke(val(0), val(0), elems(name))
	return h
})

// oneAtATime runs a credential call with no other in progress. It waits at
// most ten seconds for another process.
func oneAtATime(call func() error) error {
	credLock.Lock()
	defer credLock.Unlock()
	if h := credMutex(); h != 0 {
		// A mutex belongs to the thread that waited for it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		const object0, abandoned = 0, 0x80 // abandoned: its owner ended, and it is ours
		if r, _ := pWaitForSingleObject.Call(h, 10_000); uint32(r) != object0 && uint32(r) != abandoned {
			return errCredBusy
		}
		defer pReleaseMutex.Call(h)
	}
	return call()
}
