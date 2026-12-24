package shell

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLocalInstanceGreetsWithItsProcess(t *testing.T) {
	dir, err := os.MkdirTemp("", "g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	li, err := AcquireLocal(context.Background(), "org.example.Greeting", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer li.Close()
	c, err := net.Dial("unix", li.path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	if g := readGreeting(bytes.NewReader(line)); g.PID != os.Getpid() || !g.Line {
		t.Fatalf("greeting %+v, want process %d taking a line", g, os.Getpid())
	}
	// An earlier version reads at most this much, and knows only the process.
	var earlier struct {
		PID int `json:"pid"`
	}
	if err := json.Unmarshal(line, &earlier); err != nil || earlier.PID != os.Getpid() || len(line) > 64 {
		t.Fatalf("an earlier version reads %+v from %d bytes: %v", earlier, len(line), err)
	}
}

// A message is delivered at the end of its line, without the sender closing.
func TestLocalInstanceTakesAMessageLeftOpen(t *testing.T) {
	dir, err := os.MkdirTemp("", "m")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	li, err := AcquireLocal(context.Background(), "org.example.Open", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer li.Close()
	c, err := net.Dial("unix", li.path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	readGreeting(c)
	if _, err := c.Write([]byte(`{"args":["held"]}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-li.Events():
		if len(a.Args) != 1 || a.Args[0] != "held" {
			t.Fatalf("activation %+v", a)
		}
		if n, err := c.Read(make([]byte, 1)); n != 1 {
			t.Fatalf("no answer to the message: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no activation")
	}
}

// An earlier version of the running copy reads to the end of the stream before
// it closes. A later launch must not keep it, or itself, waiting.
func TestLocalInstanceHandsOverToAReaderToTheEnd(t *testing.T) {
	// Such a version learns that the message ended from the close, which on
	// Windows does not always reach it. It is not supported there.
	if runtime.GOOS == "windows" {
		t.Skip("no handover to an earlier version on Windows")
	}
	dir, err := os.MkdirTemp("", "o")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path, err := localSocketPath("org.example.Earlier")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		c.Write([]byte(`{"pid":1}` + "\n"))
		data, err := io.ReadAll(c)
		if err != nil {
			got <- err.Error()
			return
		}
		got <- string(data)
	}()
	start := time.Now()
	li, err := AcquireLocal(context.Background(), "org.example.Earlier", []string{"later"})
	took := time.Since(start)
	if err != nil || li.Primary() {
		t.Fatalf("AcquireLocal: %v", err)
	}
	// Both ends give up after 5 seconds, so under 4 means neither had to.
	// It does not need the half-close of the stream: the later copy closes.
	if took > 4*time.Second {
		t.Errorf("AcquireLocal took %v", took)
	}
	if m := <-got; !strings.Contains(m, `"later"`) {
		t.Errorf("the running copy got %q", m)
	}
}

// A running copy that takes a line is waited for until it says it has it, and
// not for its close.
func TestLocalInstanceWaitsForACopyThatTakesALine(t *testing.T) {
	dir, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path, err := localSocketPath("org.example.Waits")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan string, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		c.Write([]byte(`{"pid":1,"line":true}` + "\n"))
		// Slow to read, so that a sender that does not wait is seen.
		time.Sleep(200 * time.Millisecond)
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- line
		c.Write([]byte("\n"))
		<-done // held open: the answer alone ends the wait
	}()
	start := time.Now()
	li, err := AcquireLocal(context.Background(), "org.example.Waits", []string{"later"})
	if err != nil || li.Primary() {
		t.Fatalf("AcquireLocal: %v", err)
	}
	// The later copy gives up after 5 seconds, so under 4 means it did not.
	if took := time.Since(start); took > 4*time.Second {
		t.Errorf("AcquireLocal took %v", took)
	}
	select {
	case line := <-got:
		if !strings.Contains(line, `"later"`) {
			t.Errorf("the running copy got %q", line)
		}
	default:
		t.Error("AcquireLocal returned before the message was read")
	}
}

// An earlier version of a later launch writes its line and closes.
func TestLocalInstanceTakesAMessageThenClosed(t *testing.T) {
	dir, err := os.MkdirTemp("", "c")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	li, err := AcquireLocal(context.Background(), "org.example.Closed", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer li.Close()
	c, err := net.Dial("unix", li.path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	readGreeting(c)
	if _, err := c.Write([]byte(`{"args":["gone"]}` + "\n")); err != nil {
		t.Fatal(err)
	}
	c.Close()
	select {
	case a := <-li.Events():
		if len(a.Args) != 1 || a.Args[0] != "gone" {
			t.Fatalf("activation %+v", a)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no activation")
	}
}

func TestReadGreetingRefuses(t *testing.T) {
	for _, s := range []string{"", "{\"pid\":7}", "nonsense\n", "{\"pid\":-1}\n", "{\"pid\":0}\n",
		"{\"pid\":4294967295}\n", strings.Repeat(" ", maxGreeting) + "{\"pid\":7}\n"} {
		if g := readGreeting(strings.NewReader(s)); g != (localGreeting{}) {
			t.Errorf("%q: %+v", s, g)
		}
	}
	if g := readGreeting(strings.NewReader("{\"pid\":7}\nrest")); g != (localGreeting{PID: 7}) {
		t.Errorf("%+v, want process 7", g)
	}
}
