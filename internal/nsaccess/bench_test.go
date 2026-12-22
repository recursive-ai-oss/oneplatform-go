package nsaccess

import (
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/a11y"
)

// A client reading a long field asks for one line after another.
func BenchmarkRangeForLine(b *testing.B) {
	s := strings.Repeat("a line of text 😀\n", 1000)
	b.ReportAllocs()
	for b.Loop() {
		if _, n := RangeForLine(s, 500); n == 0 {
			b.Fatal("no line")
		}
	}
}

// A frame's worth of changes: a hundred nodes under one that was rebuilt.
func BenchmarkQueue(b *testing.B) {
	parent := func(id a11y.NodeID) a11y.NodeID {
		if id > 1 {
			return 1
		}
		return 0
	}
	b.ReportAllocs()
	for b.Loop() {
		var q []a11y.Notification
		for i := range a11y.NodeID(100) {
			q = Add(q, a11y.Notification{Kind: a11y.NotifyValue, Node: i + 2})
		}
		q = Add(q, a11y.Notification{Kind: a11y.NotifyStructure, Node: 1})
		if q = Merge(q, parent); len(q) != 1 {
			b.Fatal(len(q))
		}
	}
}
