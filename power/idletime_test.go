package power

import (
	"context"
	"errors"
	"testing"
	"time"
)

type noIdle struct{ backend }

func (noIdle) capabilities() []Capability { return nil }

type clock struct{ backend }

func (clock) idleTime(context.Context) (time.Duration, error) { return 3 * time.Second, nil }

func TestIdleTimeAndUnsupportedThreshold(t *testing.T) {
	m := &Monitor{b: noIdle{}}
	if err := m.SetIdleThreshold(time.Minute); !errors.Is(err, ErrUnavailable) {
		t.Errorf("threshold without idle detection: %v", err)
	}
	if m.IdleThreshold() != 0 {
		t.Error("the refused threshold was kept")
	}
	if _, err := m.IdleTime(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("idle time without a clock: %v", err)
	}
	if d, err := (&Monitor{b: clock{}}).IdleTime(t.Context()); d != 3*time.Second || err != nil {
		t.Errorf("IdleTime = %v, %v", d, err)
	}
}
