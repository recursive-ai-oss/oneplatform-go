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
	enabled(id string) (bool, error)
}

// EnableAutostart writes the autostart entry, replacing an earlier one of the
// same ID.
func EnableAutostart(a Autostart) error {
	if osAutostart != nil {
		return osAutostart.enable(a)
	}
	path, err := autostartFile(a.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Exec) == "" {
		return errors.New("shell: autostart needs a command")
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
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// AutostartEnabled reports whether an entry for id exists.
func AutostartEnabled(id string) (bool, error) {
	if osAutostart != nil {
		return osAutostart.enabled(id)
	}
	path, err := autostartFile(id)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
