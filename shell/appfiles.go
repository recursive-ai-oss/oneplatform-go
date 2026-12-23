package shell

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// The files under this heading are how a Linux program that was not installed
// by a package manager tells the desktop about itself: desktop entries
// (Desktop Entry Specification), the default handlers in mimeapps.list and
// shared MIME-info.

// maxAppFile bounds a shared file read before it is rewritten.
const maxAppFile = 8 << 20

// appIDKey marks a desktop entry as written for an application, so that only
// its own entries are removed.
const appIDKey = "X-OnePlatform-AppId"

func checkAppID(id string) error {
	if id == "" || len(id) > 200 || strings.HasPrefix(id, ".") || strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) {
		return fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	return nil
}

func requireDesktopEntries(service string) error {
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly":
		return nil
	}
	return &UnavailableError{Service: service, Requirement: "a freedesktop.org desktop"}
}

func xdgDir(variable, fallback string) (string, error) {
	if d := os.Getenv(variable); filepath.IsAbs(d) {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback), nil
}

func dataHome() (string, error)   { return xdgDir("XDG_DATA_HOME", ".local/share") }
func configHome() (string, error) { return xdgDir("XDG_CONFIG_HOME", ".config") }

// readBounded returns a file's content, empty where there is none.
func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxAppFile+1))
	if err == nil && len(b) > maxAppFile {
		err = fmt.Errorf("shell: %s is larger than %d bytes", path, maxAppFile)
	}
	return b, err
}

// writeAtomic replaces a file, making its folder.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	err = errors.Join(err, f.Chmod(mode), f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// desktopString escapes a value of type string (Desktop Entry Specification,
// "Value types").
func desktopString(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(s)
}

// execArg quotes one argument of an Exec line ("The Exec key").
func execArg(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	if s != "" && !strings.ContainsAny(s, " \t\n\"'\\><~|&;$*?#()`") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(s) + `"`
}

// execLine builds an Exec value; an empty executable is the running program.
func execLine(executable string, args []string) (string, error) {
	if executable == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		// An AppImage runs from a mount that is gone after it exits.
		if img := os.Getenv("APPIMAGE"); img != "" {
			exe = img
		}
		executable = exe
	}
	parts := []string{execArg(executable)}
	for _, a := range args {
		parts = append(parts, execArg(a))
	}
	line := strings.Join(parts, " ")
	if strings.ContainsAny(line, "\x00\n\r") {
		return "", errors.New("shell: a command holds a control character")
	}
	return desktopString(line), nil
}

func handlerEntry(appID, name, exec, field, mimeTypes string) []byte {
	if name == "" {
		name = appID
	}
	return []byte("[Desktop Entry]\nType=Application\nName=" + desktopString(name) + "\nExec=" + exec + " " + field +
		"\nMimeType=" + mimeTypes + "\nNoDisplay=true\n" + appIDKey + "=" + appID + "\n")
}

// ownsEntry reports whether the desktop entry at path was written for appID.
func ownsEntry(path, appID string) (bool, error) {
	b, err := readBounded(path)
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(b)) {
		if strings.TrimRight(line, "\r\n") == appIDKey+"="+appID {
			return true, nil
		}
	}
	return false, nil
}

// editDefaults rewrites the [Default Applications] group of the user's
// mimeapps.list (MIME Applications Associations Specification): set names the
// new default of each type, and drop, when not empty, is removed wherever it
// is listed.
func editDefaults(set map[string]string, drop string) error {
	dir, err := configHome()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "mimeapps.list")
	old, err := readBounded(path)
	if err != nil {
		return err
	}
	if old == nil && len(set) == 0 {
		return nil
	}
	return writeAtomic(path, []byte(rewriteDefaults(string(old), set, drop)), 0o600)
}

func rewriteDefaults(old string, set map[string]string, drop string) string {
	const group = "[Default Applications]"
	var out []string
	inGroup, seenGroup := false, false
	add := func() {
		for _, k := range slices.Sorted(maps.Keys(set)) {
			out = append(out, k+"="+set[k])
		}
	}
	var lines []string
	if t := strings.TrimRight(old, "\n"); t != "" {
		lines = strings.Split(t, "\n")
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inGroup = trimmed == group
			out = append(out, line)
			if inGroup && !seenGroup {
				seenGroup = true
				add()
			}
			continue
		}
		key, value, ok := strings.Cut(trimmed, "=")
		if !ok || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		if _, replaced := set[strings.TrimSpace(key)]; replaced && inGroup {
			continue
		}
		if drop != "" {
			values := strings.Split(value, ";")
			if slices.Contains(values, drop) {
				values = slices.DeleteFunc(values, func(v string) bool { return v == drop || v == "" })
				if len(values) > 0 {
					out = append(out, key+"="+strings.Join(values, ";")+";")
				}
				continue
			}
		}
		out = append(out, line)
	}
	if !seenGroup && len(set) > 0 {
		out = append(out, group)
		add()
	}
	return strings.Join(out, "\n") + "\n"
}
