package windows

import "testing"

func TestSessionIsAnnouncedOnce(t *testing.T) {
	var s session
	if !s.query() || s.query() {
		t.Error("two windows asked: want one announcement")
	}
	if s.end(false) || !s.query() {
		t.Error("after a cancelled request the next is news")
	}
	if !s.end(true) || s.end(true) || s.query() {
		t.Error("the end is said once")
	}
}
