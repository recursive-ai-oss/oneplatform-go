//go:build darwin && !ios && (amd64 || arm64)

package region

import "testing"

func TestCurrent(t *testing.T) {
	s := Current()
	t.Logf("%+v", s)
	if len(s.Territory) < 2 {
		t.Fatalf("no territory: %+v", s)
	}
}
