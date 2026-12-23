package shell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Autostart describes a desktop entry that starts a program at login.
type Autostart struct {
	// ID names the entry: the file is <ID>.desktop in the user's autostart
	// folder. It must not contain a path separator.
	ID string
	// Name is the entry's display name; empty uses ID.
	Name string
	// Exec is the command line. It is written verbatim, so quote arguments
	// by the Desktop Entry rules ("%" must be doubled).
	Exec string
	// Executable and Args build the command line when Exec is empty, quoted as
	// the desktop needs; an empty Executable is the running program. Linux only.
	Executable string
	Args       []string
	// Comment is an optional description.
	Comment string
	// Icon is an optional themed icon name.
	Icon string
}

// autostartDir is $XDG_CONFIG_HOME/autostart, with ~/.config as the default
// (Desktop Application Autostart Specification).
func autostartDir() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" || !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart"), nil
}

func autostartFile(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/\x00") || strings.HasPrefix(id, ".") {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	dir, err := autostartDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, id+".desktop"), nil
}

// osAutostart replaces the desktop-entry files where the system keeps its
// start-up programs elsewhere; Windows sets it.
var osAutostart interface {
	enable(Autostart) error
	disable(id string) error
	state(id string) (AutostartStatus, error)
}

// EnableAutostart writes the autostart entry, replacing an earlier one of the
// same ID.
//
// In a Flatpak the desktop is asked through the Background portal, and may
// ask the user first; the call waits for the answer, returns [ErrCanceled] for
// a refusal, and records the entry inside the sandbox, which is what
// [AutostartState] reads. An Exec line is split at spaces there.
func EnableAutostart(a Autostart) error {
	if osAutostart != nil {
		return osAutostart.enable(a)
	}
	path, err := autostartFile(a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Exec) == "" {
		if a.Exec, err = execLine(a.Executable, a.Args); err != nil {
			return err
		}
	}
	line := func(s string) string { return strings.NewReplacer("\n", " ", "\r", " ").Replace(s) }
	name := a.Name
	if name == "" {
		name = a.ID
	}
	var b strings.Builder
	b.WriteString("[Desktop Entry]\nType=Application\n")
	b.WriteString("Name=" + line(name) + "\n")
	b.WriteString("Exec=" + line(a.Exec) + "\n")
	if a.Comment != "" {
		b.WriteString("Comment=" + line(a.Comment) + "\n")
	}
	if a.Icon != "" {
		b.WriteString("Icon=" + line(a.Icon) + "\n")
	}
	b.WriteString("X-GNOME-Autostart-enabled=true\n")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if flatpak() {
		command, err := sandboxCommand(a)
		if err != nil {
			return err
		}
		if err := requestBackground(true, command, a.Comment); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// DisableAutostart removes the entry; removing one that is not there is not an
// error.
func DisableAutostart(id string) error {
	if osAutostart != nil {
		return osAutostart.disable(id)
	}
	path, err := autostartFile(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil && flatpak() {
		if err := requestBackground(false, nil, ""); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// AutostartStatus says whether a program starts at login.
type AutostartStatus uint8

const (
	// AutostartOff: there is no entry, or it is switched off.
	AutostartOff AutostartStatus = iota
	// AutostartOn: the program starts at login.
	AutostartOn
	// AutostartRequiresApproval: the program is registered, but the person has
	// to allow it before it starts. Only a macOS login item reports it (the
	// Login Items pane of System Settings).
	AutostartRequiresApproval
)

// String returns "off", "on" or "requires approval".
func (s AutostartStatus) String() string {
	switch s {
	case AutostartOn:
		return "on"
	case AutostartRequiresApproval:
		return "requires approval"
	}
	return "off"
}

// AutostartEnabled reports whether the program starts at login: whether
// [AutostartState] is [AutostartOn].
func AutostartEnabled(id string) (bool, error) {
	s, err := AutostartState(id)
	return s == AutostartOn, err
}

// AutostartState reports what the system holds for the entry of id. An entry
// that is absent or switched off (on Linux, Hidden=true or
// X-GNOME-Autostart-enabled=false) is [AutostartOff].
func AutostartState(id string) (AutostartStatus, error) {
	if osAutostart != nil {
		return osAutostart.state(id)
	}
	path, err := autostartFile(id)
	if err != nil {
		return AutostartOff, err
	}
	b, err := readBounded(path)
	if err != nil || b == nil {
		return AutostartOff, err
	}
	for line := range strings.Lines(string(b)) {
		k, v, _ := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "Hidden" && v == "true" || k == "X-GNOME-Autostart-enabled" && v == "false" {
			return AutostartOff, nil
		}
	}
	return AutostartOn, nil
}
