//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package region

import (
	"os"
	"strings"
)

func current() Settings {
	for _, name := range []string{"LC_ALL", "LC_MEASUREMENT", "LANG"} {
		if v := os.Getenv(name); v != "" {
			return fromLocale(v)
		}
	}
	return Settings{}
}

// fromLocale reads a POSIX locale name, language[_territory][.codeset][@modifier].
func fromLocale(v string) Settings {
	v, _, _ = strings.Cut(v, ".")
	v, _, _ = strings.Cut(v, "@")
	_, territory, _ := strings.Cut(v, "_")
	s := Settings{Territory: territory}
	// Unicode CLDR, supplemental data, measurementSystem.
	switch territory {
	case "US", "LR", "MM":
		s.Units = US
	case "GB":
		s.Units = UK
	}
	return s
}
