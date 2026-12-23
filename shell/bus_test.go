package shell_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
)

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// startBus runs a private dbus-daemon with no service activation and returns
// its address; the test is skipped when the daemon is not installed.
func startBus(tb testing.TB) string {
	tb.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		tb.Skip("dbus-daemon is not installed")
	}
	dir, err := shortTemp("shelltest-")
	if err != nil {
		tb.Fatal(err)
	}
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, []byte(fmt.Sprintf(busConfig, filepath.Join(dir, "bus"))), 0o600); err != nil {
		tb.Fatal(err)
	}
	cmd := exec.Command(path, "--nofork", "--config-file="+conf, "--print-address=1")
	cmd.Env = daemonEnv(dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		tb.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		os.RemoveAll(dir)
	})
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil && err != io.EOF || addr == "" {
		tb.Fatalf("dbus-daemon printed no address: %v", err)
	}
	return addr[:len(addr)-1]
}

func dial(tb testing.TB, addr string) *dbus.Conn {
	tb.Helper()
	c, err := dbus.Dial(ctx5(tb), addr)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close() })
	return c
}

func ctx5(tb testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	tb.Cleanup(cancel)
	return ctx
}

// shortTemp makes a temporary directory with a short path: Unix socket paths
// are limited to about 100 bytes, and TMPDIR can be deeper than that.
func shortTemp(pattern string) (string, error) {
	if dir, err := os.MkdirTemp("/tmp", pattern); err == nil {
		return dir, nil
	}
	return os.MkdirTemp("", pattern)
}

// daemonEnv is all a test's bus daemon is given: its own home and XDG folders,
// so nothing it starts can reach the files of whoever runs the test.
func daemonEnv(dir string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
	for _, v := range []string{"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		sub := filepath.Join(dir, strings.ToLower(v))
		_ = os.MkdirAll(sub, 0o700)
		env = append(env, v+"="+sub)
	}
	return env
}
