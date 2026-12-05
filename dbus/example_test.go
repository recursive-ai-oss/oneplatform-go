package dbus_test

import (
	"encoding/binary"
	"fmt"

	"recursiveai.org/go/oneplatform/dbus"
)

// A message marshals to the specification's wire format and parses back, in
// either byte order.
func ExampleMessage_Marshal() {
	m := dbus.NewSignal("/org/example/Obj", "org.example.Iface", "Changed", "value", uint32(1))
	m.Serial = 1
	m.Order = binary.BigEndian
	raw, err := m.Marshal()
	if err != nil {
		panic(err)
	}
	got, err := dbus.Unmarshal(raw)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(raw), got.Member, got.Signature, got.Body)
	// Output: 120 Changed su [value 1]
}

func ExampleFrameLength() {
	m := dbus.NewMethodCall("org.example.Svc", "/", "org.example.Iface", "Ping")
	m.Serial = 5
	raw, _ := m.Marshal()
	n, err := dbus.FrameLength(raw[:16])
	fmt.Println(n == len(raw), err)
	// Output: true <nil>
}

func ExampleMatchRule_String() {
	r := dbus.MatchRule{Interface: "org.example.Iface", Member: "Changed", Args: []dbus.ArgMatch{{Index: 0, Value: "it's"}}}
	fmt.Println(r)
	// Output: type='signal',interface='org.example.Iface',member='Changed',arg0='it'\''s'
}

func ExampleSignatureOf() {
	sig, err := dbus.SignatureOf("name", uint32(3), map[string]dbus.Variant{}, []byte("raw"))
	fmt.Println(sig, err)
	// Output: sua{sv}ay <nil>
}

// Decoding into Go types: a reply body is stored into pointers.
func ExampleMessage_Store() {
	call := dbus.NewMethodCall("org.example.Svc", "/", "org.example.Iface", "Get")
	call.Serial = 1
	call.Body = []any{map[string]uint32{"a": 1, "b": 2}, []string{"x", "y"}}
	raw, _ := call.Marshal()
	m, _ := dbus.Unmarshal(raw)
	var counts map[string]uint32
	var names []string
	err := m.Store(&counts, &names)
	fmt.Println(counts["b"], names, err)
	// Output: 2 [x y] <nil>
}
