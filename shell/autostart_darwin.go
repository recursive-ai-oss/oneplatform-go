//go:build darwin && !ios

package shell

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// macOS starts a program at login from a launch agent in the user's
// ~/Library/LaunchAgents with RunAtLoad (launchd.plist(5)). The file is
// <ID>.plist and the arguments come from Exec; Name, Comment and Icon have no
// place there.
type launchAgent struct{}

func init() { osAutostart = launchAgent{} }

func agentFile(id string) (string, error) {
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "/\x00") || strings.HasPrefix(id, ".") {
		return "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", id+".plist"), nil
}

func (launchAgent) enable(a Autostart) error {
	path, err := agentFile(a.ID)
	if err != nil {
		return err
	}
	args, err := execArgs(a.Exec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, agentPlist(a.ID, args), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (launchAgent) disable(id string) error {
	path, err := agentFile(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (launchAgent) enabled(id string) (bool, error) {
	path, err := agentFile(id)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func agentPlist(label string, args []string) []byte {
	var b strings.Builder
	text := func(s string) {
		b.WriteString("<string>")
		_ = xml.EscapeText(&b, []byte(s)) // a Builder does not fail
		b.WriteString("</string>\n")
	}
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n<key>Label</key>\n")
	text(label)
	b.WriteString("<key>ProgramArguments</key>\n<array>\n")
	for _, a := range args {
		text(a)
	}
	b.WriteString("</array>\n<key>RunAtLoad</key>\n<true/>\n</dict>\n</plist>\n")
	return []byte(b.String())
}
