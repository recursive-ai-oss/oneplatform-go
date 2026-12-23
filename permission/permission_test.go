package permission_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform/permission"
)

func ExampleDeniedError() {
	denied := &permission.DeniedError{Kind: permission.Camera, Status: permission.Restricted}
	fmt.Println(denied, errors.Is(denied, permission.ErrDenied))
	// Output: permission: Camera is Restricted true
}

func TestInvalidKind(t *testing.T) {
	for _, k := range []permission.Kind{0, permission.Notifications + 1} {
		if _, err := permission.Request(context.Background(), k); !errors.Is(err, permission.ErrInvalid) {
			t.Error(k, err)
		}
	}
}
