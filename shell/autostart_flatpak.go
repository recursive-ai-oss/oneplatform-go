package shell

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/internal/portalreq"
)

// flatpak reports a Flatpak sandbox, where an autostart entry written by the
// program stays inside the sandbox and the desktop never reads it.
var flatpak = func() bool {
	_, err := os.Stat("/.flatpak-info")
	return err == nil
}

// backgroundTimeout covers the user answering the desktop's question.
const backgroundTimeout = 5 * time.Minute

// requestBackground asks the Background portal to start the program at login,
// or to stop doing so (org.freedesktop.portal.Background.RequestBackground).
// The desktop may ask the user first.
func requestBackground(start bool, command []string, reason string) error {
	ctx, cancel := context.WithTimeout(context.Background(), backgroundTimeout)
	defer cancel()
	c, err := dbus.DialSession(ctx)
	if err != nil {
		return fmt.Errorf("%w: starting at login needs the session bus: %w", ErrUnavailable, err)
	}
	defer c.Close()
	opts := map[string]dbus.Variant{"autostart": bv(start)}
	if reason != "" {
		opts["reason"] = sv(reason)
	}
	if len(command) > 0 {
		opts["commandline"] = dbus.Variant{Sig: "as", Value: command}
	}
	r, err := portalreq.Do(ctx, c, "org.freedesktop.portal.Background", "RequestBackground", []any{""}, opts)
	if err != nil {
		return fmt.Errorf("%w: the Background portal: %w", ErrUnavailable, err)
	}
	if err := responseError("org.freedesktop.portal.Background", r.Code); err != nil {
		return err
	}
	if got, _ := r.Results["autostart"].Value.(bool); start && !got {
		return ErrCanceled
	}
	return nil
}

// sandboxCommand is the command line the portal is to run.
func sandboxCommand(a Autostart) ([]string, error) {
	if line := strings.Fields(a.Exec); len(line) > 0 {
		return line, nil
	}
	exe := a.Executable
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	return append([]string{exe}, a.Args...), nil
}
