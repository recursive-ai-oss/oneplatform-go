package windows

import "strings"

// removableKey reports whether a registry path names one particular key. An
// empty part, as a trailing backslash leaves when a name was empty, would
// name the key above, which belongs to everybody; a NUL would cut the path
// short.
func removableKey(key string) bool {
	return !strings.ContainsRune(key, 0) && !strings.HasPrefix(key, `\`) &&
		!strings.HasSuffix(key, `\`) && !strings.Contains(key, `\\`) && key != ""
}
