// Package applink judges the links a system hands to a program.
package applink

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLength is the longest link accepted, in bytes.
const MaxLength = 8192

// refused are schemes that belong to browsers and file managers.
var refused = map[string]bool{"http": true, "https": true, "file": true, "ftp": true, "mailto": true,
	"javascript": true, "data": true, "about": true, "blob": true, "ws": true, "wss": true}

// scheme reports whether s has the form of a URI scheme (RFC 3986 section 3.1).
func scheme(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, c := range []byte(s) {
		letter := c|0x20 >= 'a' && c|0x20 <= 'z'
		if !letter && (i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return true
}

// Registrable reports whether an application may register for the scheme.
func Registrable(s string) bool { return scheme(s) && !refused[strings.ToLower(s)] }

// Scheme returns the lower-case scheme of a well-formed link: at most
// MaxLength bytes of UTF-8 with no control characters. A single letter is a
// drive, not a scheme.
func Scheme(link string) (string, bool) {
	if len(link) > MaxLength || !utf8.ValidString(link) || strings.IndexFunc(link, unicode.IsControl) >= 0 {
		return "", false
	}
	s, _, found := strings.Cut(link, ":")
	if !found || len(s) < 2 || !scheme(s) {
		return "", false
	}
	return strings.ToLower(s), true
}

// InArgs returns the arguments that are links with one of the schemes.
func InArgs(args, schemes []string) []string {
	var out []string
	for _, a := range args {
		s, ok := Scheme(a)
		if !ok {
			continue
		}
		for _, want := range schemes {
			if strings.EqualFold(s, want) {
				out = append(out, a)
				break
			}
		}
	}
	return out
}

// DocumentPath returns the absolute path of the existing regular file an
// argument names, as a path or a local file: URL.
func DocumentPath(arg string) (string, bool) {
	if strings.HasPrefix(arg, "file:") {
		u, err := url.Parse(arg)
		if err != nil || u.Host != "" && u.Host != "localhost" {
			return "", false
		}
		arg = u.Path
	}
	if arg == "" || len(arg) > MaxLength {
		return "", false
	}
	path, err := filepath.Abs(arg)
	if err != nil {
		return "", false
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	return path, true
}

// Documents returns the files among a command line's arguments, each once;
// options (arguments starting with "-") are not files.
func Documents(args []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if p, ok := DocumentPath(a); ok && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
