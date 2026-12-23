package shell

import (
	"context"
	"io"
	"net"
	"os"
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
	if pid := readGreeting(c); pid != os.Getpid() {
		t.Fatalf("greeting names process %d, want %d", pid, os.Getpid())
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
	if _, err := c.Write([]byte(`{"args":["held"]}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case a := <-li.Events():
		if len(a.Args) != 1 || a.Args[0] != "held" {
			t.Fatalf("activation %+v", a)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no activation")
	}
}

// An earlier version of the running copy reads to the end of the stream before
// it closes. A later launch must not keep it, or itself, waiting.
func TestLocalInstanceHandsOverToAReaderToTheEnd(t *testing.T) {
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
	if took > 4*time.Second {
		t.Errorf("AcquireLocal took %v", took)
	}
	if m := <-got; !strings.Contains(m, `"later"`) {
		t.Errorf("the running copy got %q", m)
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
		if pid := readGreeting(strings.NewReader(s)); pid != 0 {
			t.Errorf("%q: process %d", s, pid)
		}
	}
	if pid := readGreeting(strings.NewReader("{\"pid\":7}\nrest")); pid != 7 {
		t.Errorf("process %d, want 7", pid)
	}
}
