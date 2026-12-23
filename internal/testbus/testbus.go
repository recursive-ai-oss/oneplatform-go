// Package testbus runs a private D-Bus daemon for a test: no service
// activation, and its own home and XDG folders, so a test can never reach the
// services or files of whoever runs it.
package testbus

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const config = `<busconfig><type>session</type><listen>unix:path=%s</listen><auth>EXTERNAL</auth>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`

// Start runs the daemon until the test ends and returns its address. The test
// is skipped where dbus-daemon is not installed.
func Start(tb testing.TB) string {
	tb.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		tb.Skip("dbus-daemon is not installed")
	}
	dir := SocketDir(tb)
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, fmt.Appendf(nil, config, filepath.Join(dir, "bus")), 0o600); err != nil {
		tb.Fatal(err)
	}
	cmd := exec.Command(daemon, "--nofork", "--config-file="+conf, "--print-address=1")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	for _, v := range []string{"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		sub := filepath.Join(dir, v)
		if err := os.MkdirAll(sub, 0o700); err != nil {
			tb.Fatal(err)
		}
		cmd.Env = append(cmd.Env, v+"="+sub)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		tb.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		_ = cmd.Wait() // stderr is complete once it has exited
		tb.Fatalf("dbus-daemon printed no address: %v: %s", err, stderr.String())
	}
	return strings.TrimSpace(address)
}

// SocketDir returns a new folder for a test's sockets, removed when the test
// ends. A Unix socket path holds about 100 bytes, which a test's own temporary
// folder can exceed, so a long one falls back to /tmp.
func SocketDir(tb testing.TB) string {
	tb.Helper()
	dir, err := os.MkdirTemp("", "bus-")
	if err == nil && len(dir) > 90 {
		_ = os.Remove(dir)
		dir, err = os.MkdirTemp("/tmp", "bus-")
	}
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
