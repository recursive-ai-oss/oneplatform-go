package oneplatform_test

import (
	"errors"
	"math"
	"testing"

	"recursiveai.org/go/oneplatform"
)

func TestTaskbarStatus(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	w, err := app.NewWindow()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.SetBadgeCount(3); !errors.Is(err, oneplatform.ErrUnsupported) {
		t.Error(err)
	}
	if err := w.SetTaskbarProgress(oneplatform.ProgressNormal, 0.5); !errors.Is(err, oneplatform.ErrUnsupported) {
		t.Error(err)
	}
	for _, err := range []error{w.SetBadgeCount(-1), w.SetTaskbarProgress(oneplatform.ProgressPaused+1, 0),
		w.SetTaskbarProgress(oneplatform.ProgressNormal, 1.5), w.SetTaskbarProgress(oneplatform.ProgressNormal, math.NaN())} {
		if err == nil || errors.Is(err, oneplatform.ErrUnsupported) {
			t.Errorf("out of range: %v", err)
		}
	}
}
