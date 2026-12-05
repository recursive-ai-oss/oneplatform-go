package dbus_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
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

// startBus runs a private dbus-daemon for the test and returns its address.
// The test is skipped when the daemon is not installed.
func startBus(tb testing.TB) string {
	tb.Helper()
	path, err := exec.LookPath("dbus-daemon")
	if err != nil {
		tb.Skip("dbus-daemon is not installed")
	}
	dir, err := os.MkdirTemp("", "dbustest-")
	if err != nil {
		tb.Fatal(err)
	}
	conf := filepath.Join(dir, "bus.conf")
	if err := os.WriteFile(conf, []byte(fmt.Sprintf(busConfig, filepath.Join(dir, "bus"))), 0o600); err != nil {
		tb.Fatal(err)
	}
	cmd := exec.Command(path, "--nofork", "--config-file="+conf, "--print-address=1")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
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

func dial(tb testing.TB, addr string, opts ...dbus.Option) *dbus.Conn {
	tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := dbus.Dial(ctx, addr, opts...)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { c.Close() })
	return c
}

func ctx5(tb testing.TB) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	tb.Cleanup(cancel)
	return ctx
}

func TestCallAndErrors(t *testing.T) {
	c := dial(t, startBus(t))
	if n := c.UniqueName(); len(n) < 2 || n[0] != ':' {
		t.Fatalf("unique name %q", n)
	}
	ok, err := c.NameHasOwner(ctx5(t), "org.freedesktop.DBus")
	if err != nil || !ok {
		t.Fatalf("NameHasOwner = %v, %v", ok, err)
	}
	_, err = c.GetNameOwner(ctx5(t), "org.example.Absent")
	var e *dbus.Error
	if !errors.As(err, &e) || e.Name != dbus.ErrNameNameHasNoOwner {
		t.Fatalf("GetNameOwner = %v", err)
	}
	// A cancelled context ends the wait with its error and leaves the connection usable.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").Call(ctx, "org.freedesktop.DBus.ListNames"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call: %v", err)
	}
	if _, err := c.NameHasOwner(ctx5(t), "org.freedesktop.DBus"); err != nil {
		t.Fatal(err)
	}
}

func TestSignalsExportAndDispatcher(t *testing.T) {
	addr := startBus(t)
	svc, client := dial(t, addr), dial(t, addr)
	var level atomic.Uint32
	level.Store(3)
	err := svc.Export("/org/example/Obj", dbus.Interface{
		Name: "org.example.Kit",
		Methods: []dbus.Method{{Name: "Sum", In: []dbus.Arg{{Signature: "i"}, {Signature: "i"}}, Out: []dbus.Arg{{Signature: "i"}},
			Handler: func(c *dbus.Message) ([]any, error) { return []any{c.Body[0].(int32) + c.Body[1].(int32)}, nil }}},
		Properties: []dbus.Property{{Name: "Level", Signature: "u", Access: dbus.AccessReadWrite,
			Get: func() (any, error) { return level.Load(), nil },
			Set: func(v dbus.Variant) error { level.Store(v.Value.(uint32)); return nil }}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Export("/org/example/Obj"); !errors.Is(err, dbus.ErrExists) {
		t.Fatalf("second export: %v", err)
	}
	if r, err := svc.RequestName(ctx5(t), "org.example.Svc", 0); err != nil || r != dbus.NamePrimaryOwner {
		t.Fatalf("RequestName = %v, %v", r, err)
	}
	obj := client.Object("org.example.Svc", "/org/example/Obj")
	reply, err := obj.Call(ctx5(t), "org.example.Kit.Sum", int32(2), int32(40))
	if err != nil {
		t.Fatal(err)
	}
	var sum int32
	if err := reply.Store(&sum); err != nil || sum != 42 {
		t.Fatalf("Sum = %d, %v", sum, err)
	}
	if _, err := obj.Call(ctx5(t), "org.example.Kit.Sum", "x"); !isRemote(err, dbus.ErrNameInvalidArgs) {
		t.Fatalf("wrong arguments: %v", err)
	}
	if _, err := obj.Call(ctx5(t), "org.freedesktop.DBus.Properties.Set", "org.example.Kit", "Level", dbus.Variant{Sig: "u", Value: uint32(9)}); err != nil || level.Load() != 9 {
		t.Fatalf("Set: %v level=%d", err, level.Load())
	}
	if _, err := obj.Call(ctx5(t), "org.freedesktop.DBus.Properties.Set", "org.example.Kit", "Level", dbus.Variant{Sig: "s", Value: "x"}); !isRemote(err, dbus.ErrNameInvalidArgs) {
		t.Fatalf("Set with the wrong type: %v", err)
	}
	if _, err := client.Object("org.example.Svc", "/org/example").Call(ctx5(t), "org.freedesktop.DBus.Introspectable.Introspect"); err != nil {
		t.Fatalf("introspecting a path with exported children: %v", err)
	}

	// Signals reach handlers in order, through the dispatcher when one is set.
	queued := make(chan func(), 8)
	client.SetDispatcher(func(f func()) { queued <- f })
	got := make(chan uint32, 8)
	sub, err := client.Subscribe(ctx5(t), dbus.MatchRule{Interface: "org.example.Kit", Member: "Changed"}, func(m *dbus.Message) {
		got <- m.Body[0].(uint32)
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := uint32(1); i <= 3; i++ {
		if err := svc.EmitSignal(ctx5(t), "/org/example", "org.example.Kit", "Changed", i); err != nil {
			t.Fatal(err)
		}
	}
	var run []func()
	for len(run) < 3 {
		select {
		case f := <-queued:
			run = append(run, f)
		case <-time.After(5 * time.Second):
			t.Fatal("dispatcher got no signal")
		}
	}
	if len(got) != 0 {
		t.Fatal("handler ran before the dispatcher ran it")
	}
	for _, f := range run {
		f()
	}
	for want := uint32(1); want <= 3; want++ {
		if g := <-got; g != want {
			t.Fatalf("signal %d arrived as %d", want, g)
		}
	}
	if err := sub.Close(ctx5(t)); err != nil {
		t.Fatal(err)
	}
}

func isRemote(err error, name string) bool {
	var e *dbus.Error
	return errors.As(err, &e) && e.Name == name
}

func TestHandlerPanicIsReportedAndSurvived(t *testing.T) {
	addr := startBus(t)
	failed := make(chan error, 1)
	a, b := dial(t, addr), dial(t, addr, dbus.WithHandlerFailure(func(err error) { failed <- err }))
	got := make(chan struct{}, 2)
	_, err := b.Subscribe(ctx5(t), dbus.MatchRule{Member: "Boom"}, func(*dbus.Message) {
		got <- struct{}{}
		panic("on purpose")
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		a.EmitSignal(ctx5(t), "/x", "a.B", "Boom")
		<-got
		var hp *dbus.HandlerPanic
		if err := <-failed; !errors.As(err, &hp) || hp.Value != "on purpose" {
			t.Fatalf("failure = %v", err)
		}
	}
}

func TestFileDescriptorPassing(t *testing.T) {
	addr := startBus(t)
	svc, client := dial(t, addr), dial(t, addr)
	if !svc.SupportsFDs() || !client.SupportsFDs() {
		t.Skip("the bus did not agree to pass file descriptors")
	}
	// The service writes into whatever descriptor it is handed.
	svc.Export("/fd", dbus.Interface{Name: "org.example.Fd", Methods: []dbus.Method{{Name: "Write",
		Handler: func(c *dbus.Message) ([]any, error) {
			if len(c.Files) != 1 {
				return nil, fmt.Errorf("got %d files", len(c.Files))
			}
			defer c.Files[0].Close()
			_, err := c.Files[0].WriteString("through the bus")
			return nil, err
		}}}})
	svc.RequestName(ctx5(t), "org.example.Fd", 0)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	m := dbus.NewMethodCall("org.example.Fd", "/fd", "org.example.Fd", "Write")
	m.Body = []any{}
	m.Signature = ""
	idx := m.AddFile(w)
	_ = idx
	if _, err := client.Call(ctx5(t), m); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	r.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, err := r.Read(buf)
	if err != nil || string(buf[:n]) != "through the bus" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
}

func TestCloseFailsPendingCalls(t *testing.T) {
	addr := startBus(t)
	a, b := dial(t, addr), dial(t, addr)
	b.Export("/slow", dbus.Interface{Name: "a.B", Methods: []dbus.Method{{Name: "Wait", Handler: func(*dbus.Message) ([]any, error) {
		time.Sleep(300 * time.Millisecond)
		return nil, nil
	}}}})
	b.RequestName(ctx5(t), "a.Slow", 0)
	errc := make(chan error, 1)
	go func() {
		_, err := a.Object("a.Slow", "/slow").Call(context.Background(), "a.B.Wait")
		errc <- err
	}()
	time.Sleep(100 * time.Millisecond)
	a.Close()
	if err := <-errc; !errors.Is(err, dbus.ErrClosed) {
		t.Fatalf("pending call after Close: %v", err)
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("Done is not closed")
	}
}

func TestDialErrors(t *testing.T) {
	ctx := ctx5(t)
	for _, addr := range []string{"unix:path=/nonexistent/bus", "tcp:host=localhost,port=1", "unix:", "bogus"} {
		if _, err := dbus.Dial(ctx, addr); !errors.Is(err, dbus.ErrAddress) {
			t.Errorf("%q: %v", addr, err)
		}
	}
}

func BenchmarkCallRoundTrip(b *testing.B) {
	c := dial(b, startBus(b))
	ctx := context.Background()
	obj := c.Object("org.freedesktop.DBus", "/org/freedesktop/DBus")
	b.ReportAllocs()
	for b.Loop() {
		if _, err := obj.Call(ctx, "org.freedesktop.DBus.NameHasOwner", "org.freedesktop.DBus"); err != nil {
			b.Fatal(err)
		}
	}
}
