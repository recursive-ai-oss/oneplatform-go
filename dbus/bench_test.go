package dbus

import (
	"bytes"
	"testing"
)

func benchMessage() *Message {
	props := map[string]Variant{}
	for _, k := range []string{"Id", "Title", "Status", "IconName", "Category"} {
		props[k] = Variant{Sig: "s", Value: k + " value"}
	}
	m := NewMethodCall("org.example.Svc", "/org/example/Obj", "org.example.Iface", "Update", "an argument", uint32(7), props, []string{"a", "b", "c"})
	m.Serial = 12
	return m
}

func BenchmarkMarshal(b *testing.B) {
	m := benchMessage()
	raw, err := m.Marshal()
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := m.Marshal(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshal(b *testing.B) {
	raw, err := benchMessage().Marshal()
	if err != nil {
		b.Fatal(err)
	}
	m, err := Unmarshal(raw)
	if err != nil || m.Member != "Update" {
		b.Fatalf("unmarshal check: %v", err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Unmarshal(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStore(b *testing.B) {
	raw, _ := benchMessage().Marshal()
	m, _ := Unmarshal(raw)
	var s string
	var u uint32
	var props map[string]Variant
	var l []string
	if err := m.Store(&s, &u, &props, &l); err != nil || len(props) != 5 {
		b.Fatalf("store check: %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := m.Store(&s, &u, &props, &l); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalBytes(b *testing.B) {
	m := NewMethodCall("a.b", "/p", "a.b", "M", bytes.Repeat([]byte{1}, 1<<20))
	m.Serial = 1
	b.SetBytes(1 << 20)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := m.Marshal(); err != nil {
			b.Fatal(err)
		}
	}
}
