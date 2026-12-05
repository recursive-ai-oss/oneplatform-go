//go:build unix

package x11

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// testServer is a private Xvfb with a cookie, started for one test.
type testServer struct {
	Display string
	Auth    string // Xauthority file
	Cookie  []byte
	Number  int
	Log     string // Xvfb's output file
}

// startXvfb starts Xvfb with MIT-MAGIC-COOKIE-1 authorization on a display
// number nobody uses and stops it with the test. The server is isolated:
// it gets a clean environment, listens on a Unix socket only and no
// variable of the caller's desktop reaches it.
func startXvfb(t testing.TB) *testServer {
	t.Helper()
	bin, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("Xvfb is not installed")
	}
	dir := t.TempDir()
	cookie := make([]byte, 16)
	if _, err := rand.Read(cookie); err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	// Numbers are tried from a pid-derived start; a number in use makes Xvfb
	// exit at once (it removes stale locks itself), and the next one is tried.
	start := 300 + os.Getpid()%500
	for n := start; n < start+200; n++ {
		auth := filepath.Join(dir, "Xauthority")
		var f []byte
		f = AppendXauthority(f, AuthEntry{Family: FamilyLocal, Address: []byte(host), Number: strconv.Itoa(n), Name: "MIT-MAGIC-COOKIE-1", Data: cookie})
		if err := os.WriteFile(auth, f, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, fmt.Sprintf(":%d", n), "-nolisten", "tcp", "-screen", "0", "800x600x24", "-extension", "GLX", "-auth", auth) // GLX is not needed and can crash at start-up where a GPU driver is installed
		cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
		logf, _ := os.Create(filepath.Join(dir, "xvfb.log"))
		cmd.Stderr, cmd.Stdout = logf, logf
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() { cmd.Wait(); close(exited) }()
		t.Cleanup(func() {
			cmd.Process.Signal(syscall.SIGTERM) // lets Xvfb remove its socket and lock
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				cmd.Process.Kill()
				<-exited
			}
		})
		sock := fmt.Sprintf("/tmp/.X11-unix/X%d", n)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-exited:
				goto nextDisplay // another run took this number
			default:
			}
			if c, err := net.Dial("unix", sock); err == nil {
				c.Close()
				return &testServer{Display: fmt.Sprintf(":%d", n), Auth: auth, Cookie: cookie, Number: n, Log: filepath.Join(dir, "xvfb.log")}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("Xvfb did not come up; log: %s", readFile(filepath.Join(dir, "xvfb.log")))
	nextDisplay:
	}
	t.Skip("no free display number for Xvfb")
	return nil
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(bytes.TrimSpace(b)) }

// dialTest connects to the server with the cookie read from its Xauthority file.
func dialTest(t testing.TB, s *testServer, opts ...Option) *Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	opts = append([]Option{WithAuthorityFile(s.Auth)}, opts...)
	c, err := Dial(ctx, s.Display, opts...)
	if err != nil {
		t.Fatalf("Dial: %v (Xvfb log: %s)", err, readFile(s.Log))
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func testCtx(t testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// waitEvent returns the first queued event for which match returns true,
// failing the test after a timeout.
func waitEvent[T Event](t testing.TB, c *Conn, match func(T) bool) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		ev, err := c.Next(ctx)
		if err != nil {
			var zero T
			t.Fatalf("waiting for %T: %v", zero, err)
		}
		if v, ok := ev.(T); ok && (match == nil || match(v)) {
			return v
		}
	}
}

// xtestFakeInput injects input with the XTEST extension through the raw
// Send layer: type 2 key press, 3 key release, 6 motion (absolute).
func xtestFakeInput(t testing.TB, c *Conn, typ, detail uint8, x, y int16) {
	t.Helper()
	info, err := c.QueryExtension(testCtx(t), "XTEST")
	if err != nil || !info.Present {
		t.Skip("XTEST is not available")
	}
	body := make([]byte, 32)
	body[0], body[1] = typ, detail
	// FakeInput: type, detail, 2 pad, time(4), root(4), 8 pad, rootX(2), rootY(2), 7 pad, deviceid.
	body[20], body[21] = byte(x), byte(x>>8)
	body[22], body[23] = byte(y), byte(y>>8)
	if err := c.Send(info.MajorOpcode, 2, body[:32]); err != nil {
		t.Fatal(err)
	}
}
