//go:build linux

package wlbackend

import (
	"reflect"
	"testing"

	"recursiveai.org/go/oneplatform/internal/backend"
	"recursiveai.org/go/oneplatform/internal/linux/wl"
)

func TestGroupFormats(t *testing.T) {
	got := GroupFormats([]wl.DmabufFormat{{Fourcc: 2, Modifier: 9}, {Fourcc: 1, Modifier: 0}, {Fourcc: 2, Modifier: 0}})
	want := []backend.DMABufFormat{{Fourcc: 2, Modifiers: []uint64{9, 0}}, {Fourcc: 1, Modifiers: []uint64{0}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}
