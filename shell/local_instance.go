package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"recursiveai.org/go/oneplatform/windows"
)

// maxLocalMessage bounds what one later launch may send over the socket.
const maxLocalMessage = 1 << 20

// LocalInstance is [Instance] without a D-Bus session: the first copy listens
// on a private per-user Unix socket and later copies hand their arguments
// over it. It is meant for sessions with no bus; [Acquire] is the normal
// choice on a desktop.
type LocalInstance struct {
	primary bool
	path    string
	ln      net.Listener
	events  *queue[Activation]
	mu      sync.Mutex
	closed  bool
}

// The running copy speaks first: a line with its process id. On Windows only a
// process the user just started may give away the right to come to the front,
// so the later copy passes that right on before it hands over its arguments.
//
// Line says that the running copy takes the arguments at the end of their line
// and answers with a line of its own once it has them. Neither end relies on
// seeing the other close: on Windows a close does not always reach a reader
// that waits on a Unix socket. An earlier version does not say Line and reads
// to the end of the stream; handing over to one is not supported on Windows.
// Fields a reader does not know are ignored.
type localGreeting struct {
	PID  int  `json:"pid"`
	Line bool `json:"line,omitempty"`
}

// maxGreeting bounds the greeting line.
const maxGreeting = 64

// readGreeting returns what the other end announced, the zero value for no
// greeting or for one that does not name a single process.
func readGreeting(r io.Reader) localGreeting {
	var line []byte
	var b [1]byte
	for len(line) < maxGreeting {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return localGreeting{}
		}
		if b[0] == '\n' {
			var g localGreeting
			// The highest value means any process to AllowSetForegroundWindow.
			if json.Unmarshal(line, &g) != nil || g.PID <= 0 || uint64(g.PID) >= math.MaxUint32 {
				return localGreeting{}
			}
			return g
		}
		line = append(line, b[0])
	}
	return localGreeting{}
}

type localMessage struct {
	Args  []string `json:"args"`
	Token string   `json:"token,omitempty"`
}

// localSocketPath is $XDG_RUNTIME_DIR/<id>.sock, or a per-user 0700 folder in
// the temporary directory when there is no runtime directory.
func localSocketPath(id string) (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if runtime.GOOS == "windows" && dir == "" {
		// %TEMP% is the user's own folder, readable by nobody else.
		return filepath.Join(os.TempDir(), id+".sock"), nil
	}
	if dir == "" {
		return privateSocket(filepath.Join(os.TempDir(), fmt.Sprintf("oneplatform-%d", os.Getuid())), id)
	}
	return filepath.Join(dir, id+".sock"), nil
}

// maxSocketPath is what fits a Unix socket address: sun_path holds 104 bytes
// on macOS and 108 on Linux, with its end.
const maxSocketPath = 100

// privateSocket is id's socket in dir, a folder only the user can open.
func privateSocket(dir, id string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Lstat: a link another user planted in a shared folder is not followed.
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("shell: %s is not private to the user", dir)
	}
	return filepath.Join(dir, id+".sock"), nil
}

// AcquireLocal claims id over a private Unix socket. The id must be a valid
// application id (letters, digits, dots, dashes, underscores). The first
// caller is primary; a later caller sends args to it and is not. A socket left
// by a crashed primary is replaced.
func AcquireLocal(ctx context.Context, id string, args []string, opts ...InstanceOption) (*LocalInstance, error) {
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "/\\\x00") || strings.HasPrefix(id, ".") {
		return nil, fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	var cfg instanceConfig
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.token == "" {
		cfg.token = os.Getenv("XDG_ACTIVATION_TOKEN")
	}
	path, err := localSocketPath(id)
	if err != nil {
		return nil, err
	}
	if len(path) > maxSocketPath && runtime.GOOS != "windows" {
		if path, err = privateSocket(fmt.Sprintf("/tmp/oneplatform-%d", os.Getuid()), id); err != nil {
			return nil, err
		}
	}
	if len(path) > maxSocketPath {
		// sun_path holds about 108 bytes; fail with the reason rather than a
		// bind error.
		return nil, fmt.Errorf("shell: socket path %q is too long for a Unix socket", path)
	}
	li := &LocalInstance{path: path, events: newQueue[Activation]()}
	for attempt := 0; attempt < 3; attempt++ {
		ln, err := net.Listen("unix", path)
		if err == nil {
			os.Chmod(path, 0o600)
			li.ln, li.primary = ln, true
			go li.serve()
			return li, nil
		}
		var d net.Dialer
		c, derr := d.DialContext(ctx, "unix", path)
		if derr == nil {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			g := readGreeting(c)
			if g.PID > 0 {
				windows.AllowForeground(g.PID) // false where there is no such rule
			}
			b, _ := json.Marshal(localMessage{Args: args, Token: cfg.token})
			_, werr := c.Write(append(b, '\n'))
			// A copy that takes the line says when it has it. Closing first, or
			// ending the program, can lose it, on Windows above all. For an
			// earlier version this end closes at once.
			if werr == nil && g.Line {
				// One byte of the answer, or the end of the stream.
				c.Read(make([]byte, 1))
			}
			li.events.close()
			return li, werr
		}
		if ctx.Err() != nil {
			li.events.close()
			return nil, ctx.Err()
		}
		// Nobody answers: the socket is stale. Remove it and claim again.
		if !errors.Is(derr, os.ErrNotExist) {
			os.Remove(path)
		}
	}
	li.events.close()
	return nil, fmt.Errorf("shell: could not claim %s", path)
}

func (li *LocalInstance) serve() {
	for {
		c, err := li.ln.Accept()
		if err != nil {
			return
		}
		go li.handle(c)
	}
}

func (li *LocalInstance) handle(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	if g, err := json.Marshal(localGreeting{PID: os.Getpid(), Line: true}); err == nil {
		c.Write(append(g, '\n')) // a caller that has gone is found by the read
	}
	// The message is one line: it is complete without waiting for the other end
	// to close, and whatever happens to the connection after it.
	data, err := bufio.NewReader(io.LimitReader(c, maxLocalMessage+1)).ReadBytes('\n')
	if err != nil || len(data) > maxLocalMessage {
		return
	}
	var m localMessage
	if json.Unmarshal(data, &m) != nil {
		return
	}
	if len(m.Args) > maxActivationArgs {
		m.Args = m.Args[:maxActivationArgs]
	}
	a := Activation{Kind: ActivateRequest, Args: m.Args, ActivationToken: m.Token}
	if uris := splitArgs(m.Args); len(uris) > 0 {
		a.Kind, a.URIs = OpenRequest, uris
	}
	li.events.push(a)
	c.Write([]byte{'\n'}) // the sender may have gone
}

// Primary reports whether this is the running instance.
func (li *LocalInstance) Primary() bool { return li.primary }

// Events returns the channel of later launches; it is closed on Close and, for
// a non-primary instance, at once.
func (li *LocalInstance) Events() <-chan Activation { return li.events.out }

// Close stops listening and removes the socket. It is safe to call more than
// once.
func (li *LocalInstance) Close() error {
	li.mu.Lock()
	if li.closed {
		li.mu.Unlock()
		return nil
	}
	li.closed = true
	li.mu.Unlock()
	if li.ln != nil {
		li.ln.Close() // removes the socket file
	}
	li.events.close()
	return nil
}
