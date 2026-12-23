//go:build !windows && !(darwin && !ios && (amd64 || arm64))

package region

import "testing"

func TestFromLocale(t *testing.T) {
	for locale, want := range map[string]Settings{"sv_SE.UTF-8": {"SE", Metric}, "en_US": {"US", US},
		"en_GB@euro": {"GB", UK}, "C": {}} {
		if got := fromLocale(locale); got != want {
			t.Errorf("%s: %+v", locale, got)
		}
	}
}
