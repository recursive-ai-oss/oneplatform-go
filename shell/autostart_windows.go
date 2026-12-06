//go:build windows

package shell

import (
	"errors"
	"fmt"
	"strings"

	w32 "recursiveai.org/go/oneplatform/internal/ffi/windows"
)

// Windows starts a program at sign-in from a value under the Run key
// (https://learn.microsoft.com/windows/win32/setupapi/run-and-runonce-registry-keys).
// The value name is the Autostart ID and the data is the command line in
// Exec; Name, Comment and Icon have no place there.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

type winAutostart struct{}

func init() { osAutostart = winAutostart{} }

func runValue(id string) (string, error) {
	if id == "" || len(id) > 255 || strings.ContainsAny(id, "\\/\x00") {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return id, nil
}

func (winAutostart) enable(a Autostart) error {
	id, err := runValue(a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Exec) == "" {
		return errors.New("shell: autostart needs a command")
	}
	return w32.RegSetString(runKey, id, a.Exec)
}

func (winAutostart) disable(id string) error {
	id, err := runValue(id)
	if err != nil {
		return err
	}
	w32.RegDelete(runKey, id)
	return nil
}

func (winAutostart) enabled(id string) (bool, error) {
	id, err := runValue(id)
	if err != nil {
		return false, err
	}
	_, ok := w32.RegGetString(runKey, id)
	return ok, nil
}
