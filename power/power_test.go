package power_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform/power"
)

func ExampleSimulated() {
	m := power.Simulated(func(e power.Event) { fmt.Println(e.Kind) })
	m.Report(power.Event{Kind: power.ScreenLocked})
	m.Report(power.Event{Kind: power.ScreenLocked})
	m.Report(power.Event{Kind: power.ScreenUnlocked})
	// Output:
	// ScreenLocked
	// ScreenUnlocked
}

func TestSimulatedHoldsNothing(t *testing.T) {
	m := power.Simulated(nil)
	if _, err := m.Inhibit(context.Background(), power.Sleep, "x"); !errors.Is(err, power.ErrUnavailable) {
		t.Fatalf("Inhibit = %v", err)
	}
	if slices.Contains(m.Capabilities(), power.CapInhibit) {
		t.Fatal("a simulated monitor claims it can hold the machine awake")
	}
}
