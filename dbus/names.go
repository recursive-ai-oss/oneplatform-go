package dbus

// ObjectPath is a D-Bus object path such as "/org/example/Obj".
type ObjectPath string

// Valid reports whether p is a valid object path: "/", or "/" followed by
// non-empty elements of [A-Za-z0-9_] separated by single slashes, with no
// trailing slash (specification, Valid Object Paths).
func (p ObjectPath) Valid() bool {
	if p == "/" {
		return true
	}
	if len(p) < 2 || p[0] != '/' {
		return false
	}
	prev := byte('/')
	for i := 1; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '/':
			if prev == '/' {
				return false
			}
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
		prev = c
	}
	return prev != '/'
}

func isNameStart(c byte, dash bool) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || dash && c == '-'
}

func isNameChar(c byte, dash bool) bool {
	return isNameStart(c, dash) || c >= '0' && c <= '9'
}

// ValidMemberName reports whether s is a valid method or signal name: 1 to
// 255 bytes of [A-Za-z0-9_], not starting with a digit.
func ValidMemberName(s string) bool {
	if len(s) == 0 || len(s) > 255 || !isNameStart(s[0], false) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isNameChar(s[i], false) {
			return false
		}
	}
	return true
}

// ValidInterfaceName reports whether s is a valid interface name, which is
// also the form of an error name: two or more member-style elements separated
// by dots, at most 255 bytes.
func ValidInterfaceName(s string) bool { return validDotted(s, false, false) }

// ValidBusName reports whether s is a valid unique (":1.42") or well-known
// ("org.example.Service") bus name.
func ValidBusName(s string) bool {
	if len(s) > 0 && s[0] == ':' {
		return validDotted(s[1:], true, true) && len(s) <= 255
	}
	return validDotted(s, true, false)
}

func validDotted(s string, dash, digitStart bool) bool {
	if len(s) == 0 || len(s) > 255 {
		return false
	}
	elems, start := 0, 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != '.' {
			continue
		}
		if i == start { // empty element
			return false
		}
		if !digitStart && !isNameStart(s[start], dash) {
			return false
		}
		for j := start; j < i; j++ {
			if !isNameChar(s[j], dash) {
				return false
			}
		}
		elems++
		start = i + 1
	}
	return elems >= 2
}
