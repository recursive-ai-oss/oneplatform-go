package menu_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform/keys"
	"recursiveai.org/go/oneplatform/menu"
)

func ExampleParseAccelerator() {
	a, err := menu.ParseAccelerator("ctrl+shift+s")
	fmt.Println(a, a.Key == keys.KeyS, err)
	// Output: Ctrl+Shift+S true <nil>
}

func TestAccelerator(t *testing.T) {
	for _, s := range []string{"Ctrl++", "Alt+F4", "Super+Space", "MacCtrl+Tab", "F24", "Ctrl+9", "Ctrl+[", "+"} {
		a, err := menu.ParseAccelerator(s)
		if err != nil {
			t.Fatal(err)
		}
		if b, err := menu.ParseAccelerator(a.String()); err != nil || a != b {
			t.Errorf("%q: %v does not read back: %v %v", s, a, b, err)
		}
	}
	for _, s := range []string{"", "Ctrl+", "+A", "Hyper+A", "Ctrl+F25", "Ctrl+Nope", "NUM+a"} {
		if _, err := menu.ParseAccelerator(s); !errors.Is(err, menu.ErrAccelerator) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func FuzzParseAccelerator(f *testing.F) {
	f.Add("Ctrl+Shift+S")
	f.Fuzz(func(t *testing.T, s string) {
		a, err := menu.ParseAccelerator(s)
		if err != nil {
			return
		}
		if b, err := menu.ParseAccelerator(a.String()); err != nil || a != b {
			t.Errorf("%q: %v does not read back", s, a)
		}
	})
}
