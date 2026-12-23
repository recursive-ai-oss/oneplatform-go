package secret

import (
	"errors"
	"testing"
)

func TestVaultLimits(t *testing.T) {
	for _, n := range [][2]string{{"", "a"}, {"s", ""}, {"s\x00", "a"}, {"s", "\xff"}} {
		if err := checkNames(n[0], n[1]); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: %v", n, err)
		}
	}
	if err := checkValue(make([]byte, MaxValueBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Error(err)
	}
}
