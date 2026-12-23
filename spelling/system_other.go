//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package spelling

import (
	"os"
	"strings"
)

const noDictionaryHint = " (install a Hunspell dictionary, such as the hunspell-en-us package)"

// systemProviders reads the dictionaries installed on the system, which has no
// checker of its own.
func systemProviders() []provider { return []provider{installed()} }

// userLanguage is the language of the locale variables (locale(7)).
func userLanguage() string {
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(name); v != "" {
			tag, _, _ := strings.Cut(v, ".")
			tag, _, _ = strings.Cut(tag, "@")
			if tag == "C" || tag == "POSIX" {
				return ""
			}
			return tag
		}
	}
	return ""
}
