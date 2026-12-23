//go:build darwin && !ios && (amd64 || arm64)

package darwin

import "testing"

// The method of a named class is run on an object of a class below it.
func TestSendSuper(t *testing.T) {
	Pool(func() {
		s := String("hi")
		if got := ID(SendSuper(s, "NSObject", "self")); got != s {
			t.Errorf("self = %#x, want %#x", got, s)
		}
		if got := SendSuper(s, "NSObject", "onePlatformNoSuchMethod"); got != 0 {
			t.Errorf("a missing method answered %#x", got)
		}
	})
}
