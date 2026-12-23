package appearance_test

import (
	"context"
	"fmt"

	"recursiveai.org/go/oneplatform/appearance"
)

func ExampleWatch() {
	w, err := appearance.Watch(context.Background(), func(s appearance.Settings) {
		fmt.Println("dark:", s.Scheme == appearance.SchemeDark)
	})
	if err != nil {
		return // no settings portal: keep the defaults
	}
	defer w.Close()
	fmt.Println(w.Settings().ReducedMotion)
}
