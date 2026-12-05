package dbus

import (
	"fmt"
	"os"
	"strings"
)

// Address is one parsed entry of a D-Bus server address (specification,
// Server Addresses): a transport and its key=value options.
type Address struct {
	// Transport is the part before the colon, for example "unix".
	Transport string
	// Params are the unescaped key=value options.
	Params map[string]string
}

// ParseAddresses parses a semicolon-separated address list. Values are
// unescaped (%xx), keys and the syntax are checked, and the number and length
// of entries are bounded. The error wraps [ErrAddress].
func ParseAddresses(s string) ([]Address, error) {
	if len(s) > 4096 {
		return nil, fmt.Errorf("%w: address list of %d bytes is too long", ErrAddress, len(s))
	}
	var out []Address
	for _, entry := range strings.Split(s, ";") {
		if entry == "" {
			continue
		}
		if len(out) >= 32 {
			return nil, fmt.Errorf("%w: more than 32 entries", ErrAddress)
		}
		transport, rest, ok := strings.Cut(entry, ":")
		if !ok || transport == "" {
			return nil, fmt.Errorf("%w: %q has no transport", ErrAddress, entry)
		}
		a := Address{Transport: transport, Params: map[string]string{}}
		if rest != "" {
			for _, kv := range strings.Split(rest, ",") {
				k, v, ok := strings.Cut(kv, "=")
				if !ok || k == "" {
					return nil, fmt.Errorf("%w: %q is not key=value", ErrAddress, kv)
				}
				val, err := unescapeAddress(v)
				if err != nil {
					return nil, err
				}
				a.Params[k] = val
			}
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: empty address", ErrAddress)
	}
	return out, nil
}

func unescapeAddress(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", fmt.Errorf("%w: truncated escape in %q", ErrAddress, s)
		}
		h, ok1 := unhex(s[i+1])
		l, ok2 := unhex(s[i+2])
		if !ok1 || !ok2 {
			return "", fmt.Errorf("%w: bad escape in %q", ErrAddress, s)
		}
		b.WriteByte(h<<4 | l)
		i += 2
	}
	return b.String(), nil
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// SessionAddress returns the session bus address: $DBUS_SESSION_BUS_ADDRESS,
// else the "bus" socket in $XDG_RUNTIME_DIR.
func SessionAddress() (string, error) {
	if a := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); a != "" {
		return a, nil
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return "unix:path=" + escapeAddress(d+"/bus"), nil
	}
	return "", fmt.Errorf("%w: neither DBUS_SESSION_BUS_ADDRESS nor XDG_RUNTIME_DIR is set", ErrAddress)
}

// SystemAddress returns the system bus address: $DBUS_SYSTEM_BUS_ADDRESS, else
// the conventional socket path.
func SystemAddress() string {
	if a := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"); a != "" {
		return a
	}
	return "unix:path=/var/run/dbus/system_bus_socket"
}

func escapeAddress(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_/.\\*", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String()
}
