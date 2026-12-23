//go:build linux

package wayland

import (
	"errors"
	"testing"
)

// A compositor reuses a server-allocated id as soon as it has processed the
// client's destructor request, so a destroyed id must be accepted again while
// a live one must not.
func TestServerIDReuse(t *testing.T) {
	c, _ := newPair(t)
	const id = serverIDBase
	base := c.live
	if err := c.registerServer(id, new(DataOffer)); err != nil {
		t.Fatal(err)
	}
	if err := c.registerServer(id, new(DataOffer)); !errors.Is(err, ErrMalformed) {
		t.Fatalf("live id reused: %v", err)
	}
	c.retire(id)
	if err := c.registerServer(id, new(DataOffer)); err != nil {
		t.Fatalf("destroyed id not reusable: %v", err)
	}
	if c.live != base+1 {
		t.Fatalf("live count %d, want %d", c.live, base+1)
	}
}
