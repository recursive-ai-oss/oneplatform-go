package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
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
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("oneplatform-%d", os.Getuid()))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("shell: %s is not private to the user", dir)
		}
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
	if len(path) > 100 {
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
			b, _ := json.Marshal(localMessage{Args: args, Token: cfg.token})
			_, werr := c.Write(append(b, '\n'))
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
	data, err := io.ReadAll(io.LimitReader(c, maxLocalMessage+1))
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
