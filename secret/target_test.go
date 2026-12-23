package secret

import (
	"strings"
	"testing"
)

// Different pairs of names stay different where case is ignored.
func TestTargetName(t *testing.T) {
	if got := targetName("example.org", "alice@example.org"); got != "OnePlatform:example.org/alice@example.org" {
		t.Fatal(got)
	}
	seen := map[string][2]string{}
	for _, n := range [][2]string{{"s", "ada"}, {"s", "Ada"}, {"S", "ada"}, {"a/b", "c"}, {"a", "b/c"},
		{"s", "%41;da"}, {"s", "σ"}, {"s", "ς"}, {"s", "s"}, {"s", "ſ"}, {"s", "åsa"}, {"s", "Åsa"}} {
		key := strings.ToUpper(targetName(n[0], n[1]))
		if other, ok := seen[key]; ok {
			t.Errorf("%q and %q share %s", n, other, key)
		}
		seen[key] = n
	}
}
