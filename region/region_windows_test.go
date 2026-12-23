package region

import "testing"

// Every Windows user profile has a locale, and a region in its name.
func TestCurrent(t *testing.T) {
	s := Current()
	t.Logf("%+v", s)
	if len(s.Territory) < 2 || len(s.Territory) > 3 {
		t.Fatalf("no territory: %+v", s)
	}
}
