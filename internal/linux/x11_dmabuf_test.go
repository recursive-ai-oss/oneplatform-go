//go:build linux

package linux

import (
	"reflect"
	"testing"
)

func TestMergeModifiers(t *testing.T) {
	got := mergeModifiers([]uint64{5, 0}, []uint64{0, 7, 5})
	if want := []uint64{5, 0, 7}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := mergeModifiers(nil, nil); got != nil {
		t.Fatalf("got %v", got)
	}
}
