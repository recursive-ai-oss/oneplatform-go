package dbus

import (
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

// maxAuthLine bounds one line of the authentication dialogue (specification:
// a server may refuse lines over 16 KiB).
const maxAuthLine = 16 << 10

func readAuthLine(c net.Conn) (string, error) {
	var line []byte
	var b [1]byte
	for {
		// One byte at a time: nothing after the last line may be consumed,
		// the message stream starts right behind it.
		if _, err := io.ReadFull(c, b[:]); err != nil {
			return "", fmt.Errorf("%w: reading the server's reply: %v", ErrAuth, err)
		}
		if b[0] == '\n' {
			return strings.TrimSuffix(string(line), "\r"), nil
		}
		if len(line) >= maxAuthLine {
			return "", fmt.Errorf("%w: server line over %d bytes", ErrAuth, maxAuthLine)
		}
		line = append(line, b[0])
	}
}

// authenticate runs the client side of the SASL dialogue (specification,
// Authentication Protocol): EXTERNAL with the process's user id, ANONYMOUS
// when allowed and the server rejects EXTERNAL, then NEGOTIATE_UNIX_FD when
// wantFDs, then BEGIN. It reports whether fd passing was agreed.
func authenticate(c net.Conn, anonymous, wantFDs bool) (fds bool, err error) {
	if _, err := c.Write([]byte{0}); err != nil {
		return false, fmt.Errorf("%w: %v", ErrAuth, err)
	}
	uid := os.Getuid()
	if uid < 0 {
		return false, fmt.Errorf("%w: EXTERNAL needs a unix user id on this platform", ErrAuth)
	}
	send := func(s string) error {
		_, err := c.Write([]byte(s + "\r\n"))
		return err
	}
	if err := send("AUTH EXTERNAL " + hex.EncodeToString([]byte(strconv.Itoa(uid)))); err != nil {
		return false, fmt.Errorf("%w: %v", ErrAuth, err)
	}
	line, err := readAuthLine(c)
	if err != nil {
		return false, err
	}
	if strings.HasPrefix(line, "REJECTED") && anonymous && strings.Contains(line, "ANONYMOUS") {
		if err := send("AUTH ANONYMOUS " + hex.EncodeToString([]byte("oneplatform"))); err != nil {
			return false, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		if line, err = readAuthLine(c); err != nil {
			return false, err
		}
	}
	if !strings.HasPrefix(line, "OK") {
		return false, fmt.Errorf("%w: server answered %q", ErrAuth, truncate(line, 80))
	}
	if wantFDs {
		if err := send("NEGOTIATE_UNIX_FD"); err != nil {
			return false, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		if line, err = readAuthLine(c); err != nil {
			return false, err
		}
		fds = line == "AGREE_UNIX_FD"
	}
	if err := send("BEGIN"); err != nil {
		return false, fmt.Errorf("%w: %v", ErrAuth, err)
	}
	return fds, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
