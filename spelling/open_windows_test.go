package spelling

import (
	"slices"
	"testing"
)

// Opens and closes checkers one after another, without the retries, so that
// every failure of the system shows.
func TestWindowsOpenManyTimes(t *testing.T) {
	tags, err := system{}.languages()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tags, "en-US") {
		t.Skip("no en-US checker installed")
	}
	for i := range 100 {
		if _, err := (system{}).languages(); err != nil {
			t.Errorf("%d: %v", i, err)
		}
		e, err := system{}.open("en-US")
		if err != nil {
			t.Errorf("%d: %v", i, err)
			continue
		}
		if bad, err := e.check("house tset"); err != nil || len(bad) != 1 {
			t.Errorf("%d: check: %v %v", i, bad, err)
		}
		e.close()
	}
}
