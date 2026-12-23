package spelling_test

import (
	"errors"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/spelling"
)

func TestWindowsChecker(t *testing.T) {
	c, err := spelling.New(spelling.WithLanguage("en-US"))
	if errors.Is(err, spelling.ErrUnavailable) {
		t.Skip("no en-US checker installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	if bad, err := c.Check("house tset"); err != nil || !slices.Equal(bad, []spelling.Range{{Start: 6, End: 10}}) {
		t.Errorf("check: %v %v", bad, err)
	}
	if words, err := c.Suggest("tset", 5); !slices.Contains(words, "test") || len(words) > 5 || err != nil {
		t.Errorf("suggest: %q %v", words, err)
	}
	if _, err := spelling.New(spelling.WithLanguage("tlh")); !errors.Is(err, spelling.ErrUnavailable) {
		t.Errorf("tlh: %v", err)
	}
	c.Close()
	c.Close()
	if _, err := c.Check("house"); !errors.Is(err, spelling.ErrClosed) {
		t.Errorf("closed: %v", err)
	}
}
