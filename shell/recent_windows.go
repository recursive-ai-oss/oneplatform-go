//go:build windows

package shell

// Windows keeps recent documents as shortcuts in the Recent folder, shared by
// every program, and as each program's jump list. SHAddToRecentDocs can only
// add, or clear everything for everybody, so the program notes what it added
// and clearing removes the shortcuts to those files alone.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// maxNoted bounds the note of added files; the oldest fall off.
const maxNoted = 256

type winRecent struct{}

func init() { osRecent = winRecent{} }

// notePath is the program's note, under the user's local application data.
func notePath() (string, error) {
	dir, err := os.UserCacheDir() // %LocalAppData%
	return filepath.Join(dir, "oneplatform", "recent", appName("")+".txt"), err
}

func readNote(path string) ([]string, error) {
	data, err := readBounded(path)
	if err != nil || len(data) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}

// writeNote replaces the note in one step. The folder is already the user's
// own, so there are no permissions to set.
func writeNote(path string, list []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(list, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// inApartment runs fn on one thread inside a COM apartment.
func inApartment(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// A thread already in the other kind of apartment serves as well, and is
	// not ours to leave.
	if !w32.CoInitialize(false).Failed() {
		defer w32.CoUninitialize()
	}
	return fn()
}

func (winRecent) add(path string) error {
	recentMu.Lock()
	defer recentMu.Unlock()
	note, err := notePath()
	if err != nil {
		return err
	}
	list, err := readNote(note)
	if err != nil {
		return err
	}
	// Noted before it is added, so that nothing added escapes clearing.
	list = append(slices.DeleteFunc(list, func(p string) bool { return strings.EqualFold(p, path) }), path)
	list = list[max(0, len(list)-maxNoted):]
	if err := writeNote(note, list); err != nil {
		return err
	}
	return inApartment(func() error {
		w32.AddToRecentDocs(path)
		return nil
	})
}

// sameTarget reports whether a shortcut's target is the noted file, which may
// be spelt with short names or another case.
func sameTarget(target, noted string) bool {
	if strings.EqualFold(target, noted) {
		return true
	}
	a, errA := os.Stat(target)
	b, errB := os.Stat(noted)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

func (winRecent) clear() error {
	recentMu.Lock()
	defer recentMu.Unlock()
	note, err := notePath()
	if err != nil {
		return err
	}
	list, err := readNote(note)
	if err != nil {
		return err
	}
	return inApartment(func() error {
		var errs []error
		if dir := w32.RecentFolder(); dir != "" && len(list) > 0 {
			entries, err := os.ReadDir(dir)
			errs = append(errs, err)
			for _, e := range entries {
				if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".lnk") {
					continue
				}
				lnk := filepath.Join(dir, e.Name())
				target, ok := w32.ShortcutTarget(lnk)
				if !ok || !slices.ContainsFunc(list, func(p string) bool {
					// Only a file of the same name is worth asking about.
					return strings.EqualFold(target, p) || strings.EqualFold(filepath.Base(target), filepath.Base(p)) && sameTarget(target, p)
				}) {
					continue
				}
				if err := os.Remove(lnk); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		}
		if err := w32.RemoveJumpListDestinations(); err != nil {
			errs = append(errs, fmt.Errorf("shell: clearing the jump list: %w", err))
		}
		// The note stays while anything is left to try again.
		if err := errors.Join(errs...); err != nil {
			return err
		}
		if err := os.Remove(note); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}
