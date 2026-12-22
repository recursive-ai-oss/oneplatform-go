package macos_test

import (
	"fmt"

	"recursiveai.org/go/oneplatform/macos"
)

func ExampleSetenv() {
	if err := macos.Setenv("EXAMPLE_GREETING", "hello"); err != nil {
		fmt.Println(err)
		return
	}
	v, ok := macos.Getenv("EXAMPLE_GREETING")
	fmt.Println(v, ok)
	// Output: hello true
}
