package oneplatform_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform"
)

func ExampleParseAutofillToken() {
	t, ok := oneplatform.ParseAutofillToken("shipping street-address")
	fmt.Println(t.Hint, t.Group == oneplatform.GroupShipping, ok)
	// Output: street-address true true
}

func FuzzParseAutofillToken(f *testing.F) {
	f.Add("section-a billing mobile tel webauthn")
	f.Fuzz(func(t *testing.T, s string) {
		tok, ok := oneplatform.ParseAutofillToken(s)
		if !ok && tok != (oneplatform.AutofillToken{}) {
			t.Fatalf("%q: a refused value left %+v", s, tok)
		}
	})
}
