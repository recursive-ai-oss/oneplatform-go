package permission

import (
	"context"
	"strings"
	"testing"
)

func TestConsentStore(t *testing.T) {
	old := readValue
	defer func() { readValue = old }()
	readValue = func(key, _ string) (string, bool) {
		switch {
		case strings.HasSuffix(key, `\webcam`):
			return "Deny", true
		case strings.HasSuffix(key, `\microphone\NonPackaged`):
			return "Deny", true
		}
		return "", false
	}
	for k, want := range map[Kind]Status{Camera: Denied, Microphone: Denied, Location: Granted, Notifications: Granted} {
		if got, err := Request(context.Background(), k); err != nil || got != want {
			t.Errorf("%v: %v %v, want %v", k, got, err, want)
		}
	}
}

// The real store is only read, and every kind has an answer.
func TestWindowsStatus(t *testing.T) {
	for k := Camera; k <= Notifications; k++ {
		s, err := Check(context.Background(), k)
		if err != nil || s != Granted && s != Denied {
			t.Error(k, s, err)
		}
		t.Log(k, s)
	}
}
