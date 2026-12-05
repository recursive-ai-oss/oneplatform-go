package dbus

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// signalHex is a little-endian signal with one byte argument, built from the
// specification's layout and accepted by dbus-daemon.
const signalHex = "6c04000101000000070000005700000001016f00100000002f6f72672f6578616d706c652f4f626a000000000000000002017300110000006f72672e6578616d706c652e49666163650000000000000003017300030000005369670000000000080167000179000000"

func TestUnmarshalKnownSignal(t *testing.T) {
	b, _ := hex.DecodeString(signalHex)
	m, err := Unmarshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if m.Type != TypeSignal || m.Serial != 7 || m.Path != "/org/example/Obj" || m.Interface != "org.example.Iface" ||
		m.Member != "Sig" || m.Signature != "y" || !reflect.DeepEqual(m.Body, []any{byte(0)}) {
		t.Fatalf("unexpected message %+v", m)
	}
	out, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, b) {
		t.Fatalf("marshal differs:\n got %x\nwant %x", out, b)
	}
}

func TestRoundTripBothOrders(t *testing.T) {
	bodies := []struct {
		sig  Signature
		vals []any
	}{
		{"", nil},
		{"ybnqiuxtdsog", []any{byte(7), true, int16(-2), uint16(65535), int32(-1 << 31), uint32(1<<32 - 1), int64(-1 << 63), uint64(1<<64 - 1), 1.5, "héllo", ObjectPath("/a/b"), Signature("a{sv}")}},
		{"ay", []any{[]byte{1, 2, 3}}},
		{"as", []any{[]any{"a", "", "ccc"}}},
		{"a{sv}", []any{[]DictEntry{{"k", Variant{"u", uint32(1)}}, {"z", Variant{"as", []any{"x"}}}}}},
		{"(ysi)a(ii)", []any{Struct{byte(1), "s", int32(2)}, []any{Struct{int32(1), int32(2)}, Struct{int32(3), int32(4)}}}},
		{"v", []any{Variant{"v", Variant{"(xx)", Struct{int64(1), int64(2)}}}}},
		{"h", []any{UnixFD(3)}},
	}
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, b := range bodies {
			m := &Message{Type: TypeMethodCall, Serial: 9, Path: "/p", Interface: "a.b", Member: "M", Destination: "x.y",
				Signature: b.sig, Body: b.vals, Order: order}
			raw, err := m.Marshal()
			if err != nil {
				t.Fatalf("%v %q: %v", order, b.sig, err)
			}
			got, err := Unmarshal(raw)
			if err != nil {
				t.Fatalf("%v %q: %v", order, b.sig, err)
			}
			if got.Signature != b.sig || (len(b.vals) > 0 && !reflect.DeepEqual(got.Body, b.vals)) {
				t.Fatalf("%v %q: got %#v want %#v", order, b.sig, got.Body, b.vals)
			}
			if got.Order != order {
				t.Fatalf("byte order not kept")
			}
		}
	}
}

func TestStoreIntoGoTypes(t *testing.T) {
	type rec struct {
		A int32
		B string
	}
	m := NewMethodCall("a.b", "/", "a.b", "M", map[string]Variant{"k": {"i", int32(4)}}, []rec{{1, "x"}, {2, "y"}}, []byte("hi"), uint32(5))
	m.Serial = 1
	raw, _ := m.Marshal()
	got, err := Unmarshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]Variant
	var rs []rec
	var bs []byte
	var u uint32
	if err := got.Store(&d, &rs, &bs, &u); err != nil {
		t.Fatal(err)
	}
	if d["k"].Value != int32(4) || len(rs) != 2 || rs[1].B != "y" || string(bs) != "hi" || u != 5 {
		t.Fatalf("stored %v %v %q %d", d, rs, bs, u)
	}
	var wrong string
	if err := got.Store(&wrong, &rs, &bs, &u); !errors.Is(err, ErrInvalid) {
		t.Fatalf("storing a{sv} in a string: %v", err)
	}
}

func TestEncodeRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		sig  Signature
		val  any
	}{
		{"nul in string", "s", "a\x00b"},
		{"invalid utf-8", "s", "\xff"},
		{"relative path", "o", "a/b"},
		{"wrong kind", "u", int32(1)},
		{"bad signature value", "g", "a"},
		{"struct arity", "(ii)", Struct{int32(1)}},
		{"nil", "s", nil},
		{"int has no signature", "", 1},
	}
	for _, c := range cases {
		if _, _, err := Encode(binary.LittleEndian, c.sig, c.val); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", c.name, err)
		}
	}
}

func TestSignatureLimits(t *testing.T) {
	ok := []string{"", "y", "a{sv}", "(ii)a(ss)", strings.Repeat("a", 32) + "y", strings.Repeat("(", 32) + "y" + strings.Repeat(")", 32)}
	bad := []string{"a", "(", "()", "(i", "{sv}", "a{(i)s}", "a{vs}", "a{s}", "a{sss}", "z", strings.Repeat("a", 33) + "y",
		strings.Repeat("(", 33) + "y" + strings.Repeat(")", 33), strings.Repeat("y", 256)}
	for _, s := range ok {
		if err := Signature(s).Validate(); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := Signature(s).Validate(); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: err = %v, want ErrMalformed", s, err)
		}
	}
}

// hostile builds a message with the given body signature and raw body.
func hostile(sig string, body []byte) []byte {
	m := &Message{Type: TypeSignal, Serial: 1, Path: "/", Interface: "a.b", Member: "M"}
	raw, _ := m.Marshal()
	// Rebuild with a signature field and the raw body appended.
	var fields []byte
	sigField := append([]byte{8, 1, 'g', 0, byte(len(sig))}, append([]byte(sig), 0)...)
	m2 := append([]byte{}, raw[16:16+int(binary.LittleEndian.Uint32(raw[12:]))]...)
	for len(m2)%8 != 0 {
		m2 = append(m2, 0)
	}
	fields = append(m2, sigField...)
	hdr := []byte{'l', 4, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(hdr[4:], uint32(len(body)))
	binary.LittleEndian.PutUint32(hdr[12:], uint32(len(fields)))
	out := append(hdr, fields...)
	for len(out)%8 != 0 {
		out = append(out, 0)
	}
	return append(out, body...)
}

func TestHostileBodiesAreErrors(t *testing.T) {
	huge := []byte{0xff, 0xff, 0xff, 0x7f}
	cases := map[string]struct {
		sig  string
		body []byte
	}{
		"array longer than the limit":     {"ay", []byte{0, 0, 0, 0x08}},
		"array length past the message":   {"au", append(append([]byte{}, huge...), 0, 0, 0, 0)},
		"string length past the message":  {"s", huge},
		"nonzero padding":                 {"yu", []byte{1, 9, 0, 0, 5, 0, 0, 0}},
		"variants nested past the limit":  {"v", bytes.Repeat([]byte{1, 'v', 0}, 80)},
		"bool of 2":                       {"b", []byte{2, 0, 0, 0}},
		"truncated":                       {"u", []byte{1, 2}},
		"element runs past the array end": {"ax", []byte{4, 0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8}},
	}
	for name, c := range cases {
		_, err := Unmarshal(hostile(c.sig, c.body))
		if !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: err = %v, want ErrMalformed", name, err)
		}
	}
}

func TestFrameLength(t *testing.T) {
	b, _ := hex.DecodeString(signalHex)
	if n, err := FrameLength(b); err != nil || n != len(b) {
		t.Fatalf("FrameLength = %d, %v; want %d", n, err, len(b))
	}
	if _, err := FrameLength(b[:15]); !errors.Is(err, ErrMalformed) {
		t.Fatalf("short header: %v", err)
	}
	b[0] = 'x'
	if _, err := FrameLength(b); !errors.Is(err, ErrMalformed) {
		t.Fatalf("bad byte order: %v", err)
	}
}

func TestMatchRule(t *testing.T) {
	sig := &Message{Type: TypeSignal, Sender: ":1.5", Path: "/org/example/Obj", Interface: "a.B", Member: "C", Body: []any{"value", uint32(1)}}
	yes := []MatchRule{{}, {Member: "C"}, {Sender: ":1.5"}, {Sender: "well.known"}, {PathNamespace: "/"}, {PathNamespace: "/org/example"},
		{PathNamespace: "/org/example/Obj"}, {Args: []ArgMatch{{Index: 0, Value: "value"}}}, {AnyType: true}}
	no := []MatchRule{{Type: TypeMethodCall}, {Sender: ":1.6"}, {PathNamespace: "/org/exa"}, {Path: "/org/example"},
		{Args: []ArgMatch{{Index: 1, Value: "1"}}}, {Args: []ArgMatch{{Index: 2, Value: "x"}}}, {Interface: "a"}}
	for _, r := range yes {
		if !r.Matches(sig) {
			t.Errorf("%+v should match", r)
		}
	}
	for _, r := range no {
		if r.Matches(sig) {
			t.Errorf("%+v should not match", r)
		}
	}
	if got := (MatchRule{Member: "it's", Args: []ArgMatch{{Index: 0, Value: "a,b"}}}).String(); got != `type='signal',member='it'\''s',arg0='a,b'` {
		t.Errorf("String = %s", got)
	}
}

func TestAddresses(t *testing.T) {
	a, err := ParseAddresses("unix:path=/run/user/1000/bus,guid=abc;unix:abstract=/tmp/dbus-x%2dy")
	if err != nil || len(a) != 2 || a[0].Params["path"] != "/run/user/1000/bus" || a[1].Params["abstract"] != "/tmp/dbus-x-y" {
		t.Fatalf("%+v %v", a, err)
	}
	for _, bad := range []string{"", "unix", "unix:path", "unix:path=%zz", "unix:path=%4", strings.Repeat("a:b=c;", 40)} {
		if _, err := ParseAddresses(bad); !errors.Is(err, ErrAddress) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestNames(t *testing.T) {
	for s, want := range map[string]bool{"org.example.A": true, "a.b": true, "a": false, "a..b": false, ".a.b": false, "1a.b": false, "a.b-c": false} {
		if ValidInterfaceName(s) != want {
			t.Errorf("interface %q = %v", s, !want)
		}
	}
	for s, want := range map[string]bool{":1.42": true, "org.a-b.C": true, "org": false, ":1": false, "": false} {
		if ValidBusName(s) != want {
			t.Errorf("bus name %q = %v", s, !want)
		}
	}
	for s, want := range map[string]bool{"/": true, "/a/b_1": true, "": false, "a": false, "/a/": false, "//": false, "/a-b": false} {
		if ObjectPath(s).Valid() != want {
			t.Errorf("path %q = %v", s, !want)
		}
	}
}

func FuzzUnmarshal(f *testing.F) {
	b, _ := hex.DecodeString(signalHex)
	f.Add(b)
	m := NewMethodCall("a.b", "/p", "a.b", "M", map[string]Variant{"k": {"v", Variant{"(ia{ss})", Struct{int32(1), []DictEntry{{"a", "b"}}}}}}, []string{"x"})
	m.Serial = 3
	m.Order = binary.BigEndian
	big, _ := m.Marshal()
	f.Add(big)
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := Unmarshal(data)
		if err != nil {
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("error does not wrap ErrMalformed: %v", err)
			}
			return
		}
		if got.Type > TypeSignal {
			return // the specification says to ignore unknown types; they cannot be built, so not re-marshalled
		}
		// What parses must marshal again, and parse to the same message.
		again, err := got.Marshal()
		if err != nil {
			t.Fatalf("parsed message does not marshal: %v", err)
		}
		back, err := Unmarshal(again)
		if err != nil {
			t.Fatalf("remarshalled message does not parse: %v", err)
		}
		if back.Signature != got.Signature || back.Serial != got.Serial || back.Member != got.Member {
			t.Fatalf("round trip changed the message")
		}
	})
}

func FuzzFrameLength(f *testing.F) {
	b, _ := hex.DecodeString(signalHex)
	f.Add(b[:16])
	f.Fuzz(func(t *testing.T, data []byte) {
		n, err := FrameLength(data)
		if err == nil && (n < 16 || n > MaxMessageLength) {
			t.Fatalf("length %d out of range", n)
		}
		if err != nil && !errors.Is(err, ErrMalformed) {
			t.Fatalf("error does not wrap ErrMalformed: %v", err)
		}
	})
}

func FuzzSignature(f *testing.F) {
	for _, s := range []string{"", "a{sv}", "(ii)", "a(ya{s(ii)})", "((("} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sig := Signature(s)
		types, err := sig.Split()
		if err != nil {
			if !errors.Is(err, ErrMalformed) {
				t.Fatalf("error does not wrap ErrMalformed: %v", err)
			}
			return
		}
		if strings.Join(sigStrings(types), "") != s {
			t.Fatalf("Split lost bytes of %q", s)
		}
	})
}

func sigStrings(l []Signature) []string {
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = string(s)
	}
	return out
}

func FuzzParseAddresses(f *testing.F) {
	f.Add("unix:path=/run/bus,guid=ab;unix:abstract=x%41")
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := ParseAddresses(s); err != nil && !errors.Is(err, ErrAddress) {
			t.Fatalf("error does not wrap ErrAddress: %v", err)
		}
	})
}

func FuzzDecodeBody(f *testing.F) {
	f.Add("a{sv}", []byte{0, 0, 0, 0})
	f.Add("(yu)as", []byte{1, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, sig string, body []byte) {
		if _, err := DecodeDynamic(binary.LittleEndian, Signature(sig), body); err != nil && !errors.Is(err, ErrMalformed) {
			t.Fatalf("error does not wrap ErrMalformed: %v", err)
		}
		var v any
		if err := Decode(binary.BigEndian, Signature(sig), body, &v); err != nil && !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrInvalid) {
			t.Fatalf("unexpected error type: %v", err)
		}
	})
}
