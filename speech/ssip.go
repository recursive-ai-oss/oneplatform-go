package speech

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Limits on what the service may send. A voice list is long: eSpeak NG offers
// every language in every voice variant, about 15 000 lines.
const (
	maxLine  = 4 << 10
	maxLines = 64 << 10
	maxReply = 8 << 20
)

// reply is one SSIP response: "NNN-data" lines and a final "NNN text" line.
type reply struct {
	code int
	data []string
	text string
}

func readReply(r *bufio.Reader) (reply, error) {
	var out reply
	size := 0
	for {
		line, err := r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return out, errors.New("speech: line too long")
		}
		if err != nil {
			return out, err
		}
		s := strings.TrimRight(string(line), "\r\n")
		if len(s) < 3 {
			return out, fmt.Errorf("speech: malformed reply %q", s)
		}
		code, err := strconv.Atoi(s[:3])
		if err != nil || code < 100 || code > 999 {
			return out, fmt.Errorf("speech: malformed reply %.80q", s)
		}
		out.code = code
		if len(s) > 3 && s[3] == '-' {
			size += len(s)
			if len(out.data) == maxLines || size > maxReply {
				return out, errors.New("speech: reply too long")
			}
			out.data = append(out.data, s[4:])
			continue
		}
		if len(s) > 4 {
			out.text = s[4:]
		}
		return out, nil
	}
}

type conn struct {
	c    net.Conn
	in   chan reply
	quit chan struct{}
}

func dial(address string) (*conn, error) {
	if runtime.GOOS != "linux" && address == "" {
		return nil, ErrUnavailable
	}
	if address == "" {
		address = os.Getenv("SPEECHD_ADDRESS")
	}
	network, target := "unix", ""
	switch method, rest, _ := strings.Cut(address, ":"); method {
	case "", "unix_socket":
		target = rest
	case "inet_socket":
		network, target = "tcp", rest
	default:
		return nil, fmt.Errorf("%w: unknown address %q", ErrUnavailable, address)
	}
	if target == "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, ErrUnavailable
		}
		target = filepath.Join(dir, "speech-dispatcher", "speechd.sock")
	}
	nc, err := net.DialTimeout(network, target, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	c := &conn{c: nc, in: make(chan reply, 64), quit: make(chan struct{})}
	go c.read(nc)
	return c, nil
}

func (c *conn) read(r io.Reader) {
	defer close(c.in)
	br := bufio.NewReaderSize(r, maxLine)
	for {
		rep, err := readReply(br)
		if err != nil {
			return
		}
		select {
		case c.in <- rep:
		case <-c.quit:
			return
		}
	}
}

func (c *conn) send(line string) error {
	c.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := io.WriteString(c.c, line+"\r\n")
	return err
}

func (c *conn) close() {
	close(c.quit)
	c.c.Close()
}
