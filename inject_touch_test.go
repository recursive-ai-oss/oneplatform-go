package oneplatform_test

import (
	"fmt"
	"log"
	"slices"
	"testing"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
)

func touches(app *oneplatform.App) (out []string) {
	for _, e := range drain(app) {
		if t, ok := e.(event.Touch); ok {
			out = append(out, fmt.Sprintf("%v %d %g,%g", t.Phase, t.ID, t.X, t.Y))
		}
	}
	return out
}

func TestInjectedTouchGestures(t *testing.T) {
	app, w := headless(t)
	inj := app.Injector()
	for _, c := range []struct {
		name string
		do   func()
		want []string
	}{
		{"tap", func() { inj.TouchTap(w, 3, 20, 30) }, []string{"down 3 20,30", "up 3 20,30"}},
		{"swipe", func() { inj.TouchSwipe(w, 0, 100, 10, 300, 50, 2) },
			[]string{"down 0 100,10", "move 0 200,30", "move 0 300,50", "up 0 300,50"}},
		{"no steps", func() { inj.TouchSwipe(w, 0, 1, 1, 2, 2, -5) },
			[]string{"down 0 1,1", "move 0 2,2", "up 0 2,2"}},
		{"pinch in", func() { inj.TouchPinch(w, 400, 60, 300, 100, 1) },
			[]string{"down 0 250,60", "down 1 550,60", "move 0 350,60", "move 1 450,60", "up 0 350,60", "up 1 450,60"}},
	} {
		c.do()
		if got := touches(app); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if n := app.Input().TouchCount(); n != 0 {
			t.Errorf("%s left %d contacts down", c.name, n)
		}
	}
}

func ExampleInjector_TouchSwipe() {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		log.Fatal(err)
	}
	defer app.Close()
	win, err := app.NewWindow()
	if err != nil {
		log.Fatal(err)
	}
	app.Injector().TouchSwipe(win, 0, 100, 100, 300, 100, 2)
	for _, line := range touches(app) {
		fmt.Println(line)
	}
	// Output:
	// down 0 100,100
	// move 0 200,100
	// move 0 300,100
	// up 0 300,100
}
