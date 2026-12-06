package windows_test

import (
	"fmt"

	"recursiveai.org/go/oneplatform/windows"
)

// On systems other than Windows the extras report false.
func ExampleAttachParentConsole() {
	if windows.AttachParentConsole() {
		fmt.Println("attached")
	}
}
