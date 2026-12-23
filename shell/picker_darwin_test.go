//go:build darwin && !ios && (amd64 || arm64)

package shell

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The panel opens, and ending the context closes it.
func TestMacColorPanelEndsWithContext(t *testing.T) {
	startMac(t) // skips without a live desktop
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := new(Desktop).PickColor(ctx, ColorPicker{})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) < 600*time.Millisecond {
		t.Errorf("PickColor: %v after %v", err, time.Since(start))
	}
}
