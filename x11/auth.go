package x11

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Authority families in an Xauthority entry (X Consortium "Xau" file format).
const (
	FamilyInternet  uint16 = 0
	FamilyInternet6 uint16 = 6
	FamilyLocal     uint16 = 256
	FamilyWild      uint16 = 65535
)

// Limits on an Xauthority file: the file is user-writable but not trusted to
// be well formed.
const (
	maxAuthorityBytes   = 1 << 20
	maxAuthorityEntries = 4096
)

// AuthEntry is one record of an Xauthority file.
type AuthEntry struct {
	Family  uint16
	Address []byte // host name (FamilyLocal) or packed address
	Number  string // display number as text; empty matches any display
	Name    string // authorization protocol, normally "MIT-MAGIC-COOKIE-1"
	Data    []byte // the secret
}

// ParseXauthority reads an Xauthority file. Each record is: family (16-bit
// big-endian), then address, display number, protocol name and data, each a
// 16-bit big-endian length followed by that many bytes. Reading stops with an
// error at the first malformed record; at most 1 MiB and 4096 records are
// accepted.
func ParseXauthority(r io.Reader) ([]AuthEntry, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxAuthorityBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAuthorityBytes {
		return nil, &ProtocolError{What: "Xauthority file larger than 1 MiB"}
	}
	var out []AuthEntry
	for len(data) > 0 {
		if len(out) >= maxAuthorityEntries {
			return out, &ProtocolError{What: "Xauthority file has too many entries"}
		}
		var e AuthEntry
		if len(data) < 2 {
			return out, &ProtocolError{What: "Xauthority: truncated family"}
		}
		e.Family = binary.BigEndian.Uint16(data)
		data = data[2:]
		var fields [4][]byte
		for i := range fields {
			if len(data) < 2 {
				return out, &ProtocolError{What: "Xauthority: truncated field length"}
			}
			n := int(binary.BigEndian.Uint16(data))
			data = data[2:]
			if n > len(data) {
				return out, &ProtocolError{What: "Xauthority: field longer than the file"}
			}
			fields[i] = data[:n:n]
			data = data[n:]
		}
		e.Address = append([]byte(nil), fields[0]...)
		e.Number = string(fields[1])
		e.Name = string(fields[2])
		e.Data = append([]byte(nil), fields[3]...)
		out = append(out, e)
	}
	return out, nil
}

// AppendXauthority appends one record in the Xauthority format.
func AppendXauthority(dst []byte, e AuthEntry) []byte {
	dst = binary.BigEndian.AppendUint16(dst, e.Family)
	for _, f := range [][]byte{e.Address, []byte(e.Number), []byte(e.Name), e.Data} {
		dst = binary.BigEndian.AppendUint16(dst, uint16(len(f)))
		dst = append(dst, f...)
	}
	return dst
}

// Display is a parsed display name.
type Display struct {
	Host   string // empty or "unix" for the local Unix socket
	Number int    // display number
	Screen int    // default screen, from the ".N" suffix
}

// ParseDisplay parses "[host]:number[.screen]". An IPv6 host is written in
// brackets. Display numbers and screens are bounded to 0..65535.
func ParseDisplay(s string) (Display, error) {
	var d Display
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return d, fmt.Errorf("x11: display %q has no ':'", s)
	}
	d.Host = s[:i]
	if strings.HasSuffix(d.Host, "/unix") {
		d.Host = "unix"
	}
	if len(d.Host) > 2 && d.Host[0] == '[' && d.Host[len(d.Host)-1] == ']' {
		d.Host = d.Host[1 : len(d.Host)-1]
	}
	rest := s[i+1:]
	num, scr, hasScr := strings.Cut(rest, ".")
	n, err := strconv.ParseUint(num, 10, 16)
	if err != nil {
		return d, fmt.Errorf("x11: display %q has a bad display number", s)
	}
	d.Number = int(n)
	if hasScr {
		sc, err := strconv.ParseUint(scr, 10, 16)
		if err != nil {
			return d, fmt.Errorf("x11: display %q has a bad screen number", s)
		}
		d.Screen = int(sc)
	}
	return d, nil
}

// IsLocal reports whether the display is reached over a Unix socket.
func (d Display) IsLocal() bool { return d.Host == "" || d.Host == "unix" }

// authFile returns the Xauthority path: $XAUTHORITY, else ~/.Xauthority.
func authFile() string {
	if p := os.Getenv("XAUTHORITY"); p != "" {
		return p
	}
	if h := os.Getenv("HOME"); h != "" {
		return filepath.Join(h, ".Xauthority")
	}
	return ""
}

// lookupAuth finds the entry for a display in an Xauthority file. A missing
// file is not an error: the server may allow the connection without one.
func lookupAuth(path string, d Display) (AuthEntry, bool) {
	if path == "" {
		return AuthEntry{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return AuthEntry{}, false
	}
	defer f.Close()
	entries, _ := ParseXauthority(f) // entries before a malformed record still count
	return matchAuth(entries, d, hostname())
}

func hostname() string { h, _ := os.Hostname(); return h }

// matchAuth picks the first MIT-MAGIC-COOKIE-1 entry that fits the display.
func matchAuth(entries []AuthEntry, d Display, host string) (AuthEntry, bool) {
	num := strconv.Itoa(d.Number)
	var ip net.IP
	if !d.IsLocal() {
		ip = net.ParseIP(d.Host)
	}
	for _, e := range entries {
		if e.Name != "MIT-MAGIC-COOKIE-1" || (e.Number != "" && e.Number != num) {
			continue
		}
		switch e.Family {
		case FamilyWild:
			return e, true
		case FamilyLocal:
			want := host
			if !d.IsLocal() {
				want = d.Host
			}
			if bytes.Equal(e.Address, []byte(want)) {
				return e, true
			}
		case FamilyInternet, FamilyInternet6:
			if ip != nil && (bytes.Equal(e.Address, ip.To4()) || bytes.Equal(e.Address, ip.To16())) {
				return e, true
			}
		}
	}
	return AuthEntry{}, false
}

var errNoDisplay = errors.New("x11: no display: DISPLAY is not set")
