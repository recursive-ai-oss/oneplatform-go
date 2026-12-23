//go:build windows

package windows

import "testing"

func TestTargetClause(t *testing.T) {
	if a, b, ok := targetClause([]byte{2, 2, 1, 1, 0}); !ok || a != 2 || b != 4 {
		t.Fatal(a, b, ok)
	}
	if _, _, ok := targetClause([]byte{0, 0}); ok {
		t.Fatal("a clause without a target attribute")
	}
}
