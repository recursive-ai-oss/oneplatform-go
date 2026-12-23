package presence

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// The prompt test shows nothing while somebody may be at the machine. These
// read what `ioreg` prints and answer no whenever they cannot tell.

var (
	idleTime = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)
	locked   = regexp.MustCompile(`"IOConsoleLocked" = (\w+)`)
)

// unattended returns nil when `ioreg -c IOHIDSystem` shows no input for at
// least want and `ioreg -n Root -d1` shows an unlocked console.
func unattended(hid, root string, want time.Duration) error {
	found := idleTime.FindAllStringSubmatch(hid, -1)
	if len(found) == 0 {
		return errors.New("no idle time reported")
	}
	for _, m := range found {
		n, err := strconv.ParseInt(m[1], 10, 64) // nanoseconds
		if err != nil {
			return err
		}
		if time.Duration(n) < want {
			return fmt.Errorf("input %v ago", time.Duration(n).Round(time.Second))
		}
	}
	if m := locked.FindStringSubmatch(root); m == nil || m[1] != "No" {
		return errors.New("the screen is locked, or whether it is cannot be told")
	}
	return nil
}

func TestUnattended(t *testing.T) {
	hid := func(ns string) string { return "  | {\n  |   \"HIDIdleTime\" = " + ns + "\n" }
	open, shut := `"IOConsoleLocked" = No`, `"IOConsoleLocked" = Yes`
	for _, c := range []struct {
		hid, root string
		ok        bool
	}{
		{hid("900000000000"), open, true},
		{hid("599000000000"), open, false},
		{hid("900000000000") + hid("1000"), open, false},
		{hid("900000000000"), shut, false},
		{hid("900000000000"), "", false},
		{"", open, false},
		{hid("99999999999999999999999"), open, false},
	} {
		if err := unattended(c.hid, c.root, 10*time.Minute); (err == nil) != c.ok {
			t.Errorf("%q %q: %v", c.hid, c.root, err)
		}
	}
}
