package windows

import "testing"

func TestRemovableKey(t *testing.T) {
	for key, want := range map[string]bool{
		`Software\Classes\myapp`:       true,
		`Software\Classes\.md`:         true,
		"":                             false,
		`Software\Classes\`:            false,
		`Software\Classes\\shell`:      false,
		`\Software`:                    false,
		`Software\Classes\myapp\`:      false,
		"Software\\Classes\\\x00myapp": false,
	} {
		if got := removableKey(key); got != want {
			t.Errorf("%q: %v, want %v", key, got, want)
		}
	}
}
