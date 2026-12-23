package secret_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/secret"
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

// startBus runs a private dbus-daemon with no service activation, so a test can never reach the
// keyring of the user running it, and returns its address and directory.
func startBus(tb testing.TB) (addr, dir string) {
	tb.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		tb.Skip("dbus-daemon is not installed")
	}
	// Unix socket paths are limited to about 100 bytes, and TMPDIR can be deeper than that.
	dir, err = os.MkdirTemp("/tmp", "sectest-")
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
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil && err != io.EOF || line == "" {
		tb.Fatalf("dbus-daemon printed no address: %v", err)
	}
	return line[:len(line)-1], dir
}

func dial(tb testing.TB, addr string) *dbus.Conn {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	tb.Cleanup(cancel)
	c, err := dbus.Dial(ctx, addr)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close() })
	return c
}

func testCtx(tb testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	tb.Cleanup(cancel)
	return ctx
}

func TestOpenWithoutServiceIsUnavailable(t *testing.T) {
	addr, _ := startBus(t)
	_, err := secret.Open(testCtx(t), secret.WithConn(dial(t, addr)))
	if !errors.Is(err, secret.ErrUnavailable) {
		t.Fatalf("got %v, want ErrUnavailable", err)
	}
}

// fakeService is a small Secret Service: one collection, items kept in memory, an unlock prompt.
type fakeService struct {
	mu        sync.Mutex
	conn      *dbus.Conn
	locked    bool
	dismiss   bool // the prompt reports "dismissed"
	prompts   int
	items     map[dbus.ObjectPath]*fakeItem
	next      int
	sessionID dbus.ObjectPath
}

type fakeItem struct {
	label string
	attrs map[string]string
	value []byte
	ctype string
}

type secretWire struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

const (
	fSvc  = dbus.ObjectPath("/org/freedesktop/secrets")
	fColl = dbus.ObjectPath("/org/freedesktop/secrets/collection/login")
	fPrm  = dbus.ObjectPath("/org/freedesktop/secrets/prompt/u1")
)

func (f *fakeService) promptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prompts
}

func (f *fakeService) matches(it *fakeItem, want map[string]string) bool {
	for k, v := range want {
		if it.attrs[k] != v {
			return false
		}
	}
	return true
}

func startFake(t *testing.T, addr string, locked bool) *fakeService {
	t.Helper()
	f := &fakeService{conn: dial(t, addr), locked: locked, items: map[dbus.ObjectPath]*fakeItem{}, sessionID: "/org/freedesktop/secrets/session/s1"}
	if _, err := f.conn.RequestName(testCtx(t), "org.freedesktop.secrets", 0); err != nil {
		t.Fatal(err)
	}
	str := dbus.Arg{Signature: "s"}
	if err := f.conn.Export(fSvc, dbus.Interface{Name: "org.freedesktop.Secret.Service", Methods: []dbus.Method{
		{Name: "OpenSession", In: []dbus.Arg{str, {Signature: "v"}}, Out: []dbus.Arg{{Signature: "v"}, {Signature: "o"}},
			Handler: func(*dbus.Message) ([]any, error) {
				return []any{dbus.Variant{Sig: "s", Value: ""}, f.sessionID}, nil
			}},
		{Name: "ReadAlias", In: []dbus.Arg{str}, Out: []dbus.Arg{{Signature: "o"}},
			Handler: func(*dbus.Message) ([]any, error) { return []any{fColl}, nil }},
		{Name: "Unlock", In: []dbus.Arg{{Signature: "ao"}}, Out: []dbus.Arg{{Signature: "ao"}, {Signature: "o"}},
			Handler: func(*dbus.Message) ([]any, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				if f.locked {
					return []any{[]dbus.ObjectPath{}, fPrm}, nil
				}
				return []any{[]dbus.ObjectPath{fColl}, dbus.ObjectPath("/")}, nil
			}},
		{Name: "SearchItems", In: []dbus.Arg{{Signature: "a{ss}"}}, Out: []dbus.Arg{{Signature: "ao"}, {Signature: "ao"}},
			Handler: func(call *dbus.Message) ([]any, error) {
				var want map[string]string
				if err := call.Store(&want); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				var hit []dbus.ObjectPath
				for i := 1; i <= f.next; i++ {
					p := dbus.ObjectPath(fmt.Sprintf("%s/%d", fColl, i))
					if it := f.items[p]; it != nil && f.matches(it, want) {
						hit = append(hit, p)
					}
				}
				if hit == nil {
					hit = []dbus.ObjectPath{}
				}
				if f.locked {
					return []any{[]dbus.ObjectPath{}, hit}, nil
				}
				return []any{hit, []dbus.ObjectPath{}}, nil
			}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.conn.Export(f.sessionID, dbus.Interface{Name: "org.freedesktop.Secret.Session", Methods: []dbus.Method{
		{Name: "Close", Handler: func(*dbus.Message) ([]any, error) { return nil, nil }}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.conn.Export(fColl, dbus.Interface{Name: "org.freedesktop.Secret.Collection", Methods: []dbus.Method{
		{Name: "CreateItem", In: []dbus.Arg{{Signature: "a{sv}"}, {Signature: "(oayays)"}, {Signature: "b"}}, Out: []dbus.Arg{{Signature: "o"}, {Signature: "o"}},
			Handler: func(call *dbus.Message) ([]any, error) {
				var props map[string]dbus.Variant
				var sec secretWire
				var replace bool
				if err := call.Store(&props, &sec, &replace); err != nil {
					return nil, err
				}
				it := &fakeItem{value: sec.Value, ctype: sec.ContentType}
				it.label, _ = props["org.freedesktop.Secret.Item.Label"].Value.(string)
				it.attrs = map[string]string{}
				for _, e := range props["org.freedesktop.Secret.Item.Attributes"].Value.([]dbus.DictEntry) {
					it.attrs[e.Key.(string)] = e.Value.(string)
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				if replace {
					for p, old := range f.items {
						if fmt.Sprint(old.attrs) == fmt.Sprint(it.attrs) {
							delete(f.items, p)
							f.conn.Unexport(p)
						}
					}
				}
				f.next++
				p := dbus.ObjectPath(fmt.Sprintf("%s/%d", fColl, f.next))
				f.items[p] = it
				f.exportItem(t, p, it)
				return []any{p, dbus.ObjectPath("/")}, nil
			}}}}); err != nil {
		t.Fatal(err)
	}
	if err := f.conn.Export(fPrm, dbus.Interface{Name: "org.freedesktop.Secret.Prompt", Methods: []dbus.Method{
		{Name: "Prompt", In: []dbus.Arg{str}, Handler: func(*dbus.Message) ([]any, error) {
			f.mu.Lock()
			f.prompts++
			dismissed := f.dismiss
			if !dismissed {
				f.locked = false
			}
			f.mu.Unlock()
			go f.conn.EmitSignal(context.Background(), fPrm, "org.freedesktop.Secret.Prompt", "Completed", dismissed, dbus.Variant{Sig: "s", Value: ""})
			return nil, nil
		}},
		{Name: "Dismiss", Handler: func(*dbus.Message) ([]any, error) { return nil, nil }},
	}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fakeService) exportItem(t *testing.T, p dbus.ObjectPath, it *fakeItem) {
	err := f.conn.Export(p, dbus.Interface{Name: "org.freedesktop.Secret.Item",
		Methods: []dbus.Method{
			{Name: "GetSecret", In: []dbus.Arg{{Signature: "o"}}, Out: []dbus.Arg{{Signature: "(oayays)"}},
				Handler: func(*dbus.Message) ([]any, error) {
					f.mu.Lock()
					defer f.mu.Unlock()
					if f.locked {
						return nil, &dbus.Error{Name: "org.freedesktop.Secret.Error.IsLocked", Text: "locked"}
					}
					return []any{secretWire{Session: f.sessionID, Parameters: []byte{}, Value: it.value, ContentType: it.ctype}}, nil
				}},
			{Name: "Delete", Out: []dbus.Arg{{Signature: "o"}}, Handler: func(*dbus.Message) ([]any, error) {
				f.mu.Lock()
				delete(f.items, p)
				f.mu.Unlock()
				return []any{dbus.ObjectPath("/")}, nil
			}},
		},
		Properties: []dbus.Property{
			{Name: "Label", Signature: "s", Get: func() (any, error) { return it.label, nil }},
			{Name: "Attributes", Signature: "a{ss}", Get: func() (any, error) { return it.attrs, nil }},
		}})
	if err != nil {
		t.Error(err)
	}
}

func TestStoreLookupDelete(t *testing.T) {
	addr, _ := startBus(t)
	startFake(t, addr, false)
	c, err := secret.Open(testCtx(t), secret.WithConn(dial(t, addr)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	attrs := map[string]string{"app": "test", "user": "ada"}
	it, err := c.Store(testCtx(t), "Token", attrs, []byte("s3cret"), secret.WithContentType("text/x-token"))
	if err != nil || it.Label != "Token" || it.Attributes["user"] != "ada" {
		t.Fatalf("store: %+v %v", it, err)
	}
	s, err := c.Lookup(testCtx(t), map[string]string{"app": "test"})
	if err != nil || !bytes.Equal(s.Value, []byte("s3cret")) || s.ContentType != "text/x-token" {
		t.Fatalf("lookup: %+v %v", s, err)
	}
	// Storing with the same attributes replaces: one item remains.
	if _, err := c.Store(testCtx(t), "Token", attrs, []byte("new")); err != nil {
		t.Fatal(err)
	}
	items, err := c.Search(testCtx(t), attrs)
	if err != nil || len(items) != 1 {
		t.Fatalf("search after replace: %+v %v", items, err)
	}
	if s, _ := c.Lookup(testCtx(t), attrs); string(s.Value) != "new" {
		t.Fatalf("value %q", s.Value)
	}
	if _, err := c.Lookup(testCtx(t), map[string]string{"app": "other"}); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("missing item: %v", err)
	}
	if n, err := c.Delete(testCtx(t), attrs); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if _, err := c.Lookup(testCtx(t), attrs); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Lookup(testCtx(t), attrs); !errors.Is(err, secret.ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
}

func TestLockedKeyringPrompt(t *testing.T) {
	addr, _ := startBus(t)
	f := startFake(t, addr, false)
	c, err := secret.Open(testCtx(t), secret.WithConn(dial(t, addr)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	attrs := map[string]string{"app": "locked"}
	if _, err := c.Store(testCtx(t), "L", attrs, []byte("v")); err != nil {
		t.Fatal(err)
	}

	// Locked, and the user dismisses the prompt.
	f.mu.Lock()
	f.locked, f.dismiss = true, true
	f.mu.Unlock()
	if _, err := c.Lookup(testCtx(t), attrs); !errors.Is(err, secret.ErrDismissed) {
		t.Fatalf("dismissed prompt: %v", err)
	}
	if n := f.promptCount(); n != 1 {
		t.Fatalf("prompts %d", n)
	}

	// Locked, and the user unlocks: the lookup goes through.
	f.mu.Lock()
	f.dismiss = false
	f.mu.Unlock()
	s, err := c.Lookup(testCtx(t), attrs)
	if err != nil || string(s.Value) != "v" {
		t.Fatalf("after unlock: %+v %v", s, err)
	}
	if n := f.promptCount(); n != 2 {
		t.Fatalf("prompts %d", n)
	}
}

// TestGnomeKeyring runs the client against a real gnome-keyring-daemon, started on a private bus with
// its own home directory and an empty password, so the user's keyring is never involved.
func TestGnomeKeyring(t *testing.T) {
	bin, err := exec.LookPath("gnome-keyring-daemon")
	if err != nil {
		t.Skip("gnome-keyring-daemon is not installed")
	}
	addr, dir := startBus(t)
	home := filepath.Join(dir, "h")
	run := filepath.Join(dir, "r")
	for _, d := range []string{home, run, filepath.Join(home, "data")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(bin, "--foreground", "--components=secrets", "--unlock")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_RUNTIME_DIR=" + run,
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_CONFIG_HOME=" + filepath.Join(home, "cfg"),
		"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "DBUS_SESSION_BUS_ADDRESS=" + addr}
	cmd.Stdin = bytes.NewReader([]byte("\n"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })

	conn := dial(t, addr)
	var c *secret.Client
	for i := 0; i < 50; i++ {
		c, err = secret.Open(testCtx(t), secret.WithConn(conn))
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("keyring did not come up: %v", err)
	}
	defer c.Close()
	attrs := map[string]string{"app": "oneplatform-test", "account": "ada"}
	if _, err := c.Store(testCtx(t), "Test secret", attrs, []byte("p\x00ssword")); err != nil {
		t.Fatalf("store: %v", err)
	}
	s, err := c.Lookup(testCtx(t), attrs)
	if err != nil || string(s.Value) != "p\x00ssword" || s.ContentType != "text/plain" {
		t.Fatalf("lookup: %+v %v", s, err)
	}
	items, err := c.Search(testCtx(t), map[string]string{"app": "oneplatform-test"})
	if err != nil || len(items) != 1 || items[0].Label != "Test secret" || items[0].Attributes["account"] != "ada" {
		t.Fatalf("search: %+v %v", items, err)
	}
	// An empty value replaces the old one in a real keyring too.
	if _, err := c.Store(testCtx(t), "Test secret", attrs, nil); err != nil {
		t.Fatalf("store empty: %v", err)
	}
	if s, err := c.Lookup(testCtx(t), attrs); err != nil || len(s.Value) != 0 {
		t.Fatalf("lookup empty: %q %v", s.Value, err)
	}
	if n, err := c.Delete(testCtx(t), attrs); err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if _, err := c.Lookup(testCtx(t), attrs); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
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

// A call without attributes would act on every program's secrets, or on one
// picked at will.
func TestNoAttributesRefused(t *testing.T) {
	addr, _ := startBus(t)
	startFake(t, addr, false)
	c, err := secret.Open(testCtx(t), secret.WithConn(dial(t, addr)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, app := range []string{"one", "two"} {
		if _, err := c.Store(testCtx(t), app, map[string]string{"app": app}, []byte(app)); err != nil {
			t.Fatal(err)
		}
	}
	for _, attrs := range []map[string]string{nil, {}, {"app": ""}, {"app": "", "user": ""}} {
		if n, err := c.Delete(testCtx(t), attrs); n != 0 || !errors.Is(err, secret.ErrAttributes) {
			t.Errorf("delete %v: %d %v", attrs, n, err)
		}
		if _, err := c.Lookup(testCtx(t), attrs); !errors.Is(err, secret.ErrAttributes) {
			t.Errorf("lookup %v: %v", attrs, err)
		}
		if _, err := c.Store(testCtx(t), "x", attrs, []byte("x")); !errors.Is(err, secret.ErrAttributes) {
			t.Errorf("store %v: %v", attrs, err)
		}
	}
	items, err := c.Search(testCtx(t), nil)
	if err != nil || len(items) != 2 {
		t.Fatalf("items: %+v %v", items, err)
	}
}
