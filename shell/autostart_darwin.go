//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	ns "recursiveai.org/go/oneplatform/internal/ffi/darwin"
)

// macOS starts an application bundle at login once it is registered as a
// login item (SMAppService mainAppService, macOS 13; the user can switch it in
// System Settings, Login Items). The system starts the bundle itself, without
// arguments. A program outside a bundle gets a launch agent in the user's
// ~/Library/LaunchAgents with RunAtLoad (launchd.plist(5)): the file is
// <ID>.plist and the arguments come from Exec; Name, Comment and Icon have no
// place in either.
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

// SMAppServiceStatus (SMAppService.h).
const (
	statusEnabled          = 1
	statusRequiresApproval = 2
)

// appService returns the login item of the running bundle, 0 when the program
// is not in one or the system has no SMAppService. Call inside a pool.
func appService() ns.ID {
	if ns.LoadFramework("ServiceManagement") != nil || !bundled() {
		return 0
	}
	return ns.Send(ns.Class("SMAppService"), "mainAppService")
}

// change sends registerAndReturnError: or unregisterAndReturnError:.
func change(service ns.ID, selector string) error {
	var failure [8]byte
	ok := false
	ns.Buffer(failure[:], func(p uintptr) { ok = ns.Bool(service, selector, p) })
	if ok {
		return nil
	}
	text := errorText(ns.ID(binary.LittleEndian.Uint64(failure[:])))
	return macUnavailable("macOS login item", text, errors.New(text))
}

func (launchAgent) enable(a Autostart) error {
	path, err := agentFile(a.ID)
	if err != nil {
		return err
	}
	if ns.Load() == nil {
		handled := false
		ns.Pool(func() {
			if s := appService(); s != 0 {
				handled = true
				err = change(s, "registerAndReturnError:")
				if err != nil && ns.Send(s, "status") == statusRequiresApproval {
					err = nil // registered; the user decides in System Settings
				}
			}
		})
		if handled {
			return err
		}
	}
	if a.Exec == "" {
		exe := a.Executable
		if exe == "" {
			var err error
			if exe, err = os.Executable(); err != nil {
				return err
			}
		}
		a.Exec = execArg(exe)
		for _, arg := range a.Args {
			a.Exec += " " + execArg(arg)
		}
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
	if ns.Load() == nil {
		ns.Pool(func() {
			if s := appService(); s != 0 {
				if status := ns.Send(s, "status"); status == statusEnabled || status == statusRequiresApproval {
					err = change(s, "unregisterAndReturnError:")
				}
			}
		})
		if err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (launchAgent) state(id string) (AutostartStatus, error) {
	path, err := agentFile(id)
	if err != nil {
		return AutostartOff, err
	}
	state := AutostartOff
	if ns.Load() == nil {
		ns.Pool(func() {
			if s := appService(); s != 0 {
				switch ns.Send(s, "status") {
				case statusEnabled:
					state = AutostartOn
				case statusRequiresApproval:
					state = AutostartRequiresApproval
				}
			}
		})
		if state != AutostartOff {
			return state, nil
		}
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return AutostartOff, nil
	}
	if err != nil {
		return AutostartOff, err
	}
	return AutostartOn, nil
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
