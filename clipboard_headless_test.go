package oneplatform_test

import (
	"testing"

	"recursiveai.org/go/oneplatform"
)

func TestHeadlessClipboardKeepsItsText(t *testing.T) {
	a, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.Clipboard().SetText("abc"); err != nil {
		t.Fatal(err)
	}
	if got, err := a.Clipboard().Text(); got != "abc" || err != nil {
		t.Fatalf("%q, %v", got, err)
	}
}
