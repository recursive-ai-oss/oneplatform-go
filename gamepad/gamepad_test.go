package gamepad_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"testing"

	"recursiveai.org/go/oneplatform/gamepad"
)

const xbox = "030000005e040000d102000003020000,Xbox One,a:b0,b:b1,x:b2,y:b3,back:b6,start:b7,leftx:a0,lefty:a1,lefttrigger:a2,righttrigger:a5,dpup:h0.1,platform:Linux,"

func TestParseMapping(t *testing.T) {
	m, err := gamepad.ParseMapping("0300000000000000000000000000ABCD,Xbox One (Wireless) Controller,a:b0,leftx:a0~,lefttrigger:+a2,crc:12,hint:X:=1,platform:Mac OS X,")
	if err != nil || m.GUID() != "0300000000000000000000000000abcd" || m.Platform() != "Mac OS X" || m.Name() != "Xbox One (Wireless) Controller" {
		t.Fatalf("%v %+v", err, m)
	}
	for _, s := range []string{"", "# c", "  ", "xyz,Short,a:b0", "0300000000000000000000000000abc,Pad,a:b0", "0300000000000000000000000000abcd,OnlyName",
		"0300000000000000000000000000abcd,Pad,a:q1", "0300000000000000000000000000abcd,Pad,a:b-1", "0300000000000000000000000000abcd,Pad,a:h0.0", "0300000000000000000000000000abcd,Pad,a:b99999"} {
		if _, err := gamepad.ParseMapping(s); !errors.Is(err, gamepad.ErrInvalidMapping) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestParseMappingLimits(t *testing.T) {
	long := make([]byte, gamepad.MaxMappingLine+1)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := gamepad.ParseMapping(string(long)); !errors.Is(err, gamepad.ErrInvalidMapping) {
		t.Error("an over-long line must be refused")
	}
	many := "0300000000000000000000000000abcd,Pad"
	for range gamepad.MaxMappingFields + 1 {
		many += ",a:b0"
	}
	if _, err := gamepad.ParseMapping(many); !errors.Is(err, gamepad.ErrInvalidMapping) {
		t.Error("too many fields must be refused")
	}
}

func TestApply(t *testing.T) {
	m, _ := gamepad.ParseMapping(xbox)
	s := m.Apply(gamepad.Report{Buttons: []bool{true, false, false, false, false, false, false, true}, Axes: []float64{0.25, 0, -1}, Hats: []uint8{1}})
	if !s.Down(gamepad.South) || s.Down(gamepad.East) || !s.Down(gamepad.Start) || !s.Down(gamepad.DPadUp) || s.Axis(gamepad.LeftX) != 0.25 || s.Axis(gamepad.LeftTrigger) != 0 {
		t.Errorf("%+v", s)
	}
	// A report shorter than the mapping reads the missing inputs as at rest.
	if s := m.Apply(gamepad.Report{}); s.Down(gamepad.South) {
		t.Error("missing inputs must read released")
	}
}

func TestDatabase(t *testing.T) {
	db := gamepad.NewDatabase("Linux")
	n, err := db.AddText("# c\r\n" + xbox + "\r\n0300000000000000000000000000abcd,Win,a:b0,platform:Windows,\nnonsense\n")
	if n != 1 || err == nil || db.Len() != 1 {
		t.Fatalf("n=%d err=%v len=%d", n, err, db.Len())
	}
	// Same model, other checksum and version: still found. Other product: not.
	if m, ok := db.Find("030012345E040000D102000099990000"); !ok || m.Name() != "Xbox One" {
		t.Error("near match failed")
	}
	if _, ok := db.Find("030000005e040000d202000003020000"); ok {
		t.Error("another product matched")
	}
	if _, ok := db.Find("short"); ok {
		t.Error("invalid GUID matched")
	}
}

func TestXInput(t *testing.T) {
	s := gamepad.DecodeXInput(gamepad.XInputReport{Buttons: 0x1001, ThumbLX: 20000, ThumbLY: 20000, LeftTrigger: 255}, gamepad.DeadZones{Stick: 7849.0 / 32767})
	if !s.Down(gamepad.South) || !s.Down(gamepad.DPadUp) || math.Abs(s.Axis(gamepad.LeftX)-0.5799) > 1e-3 || math.Abs(s.Axis(gamepad.LeftY)+0.5799) > 1e-3 || s.Axis(gamepad.LeftTrigger) != 1 {
		t.Errorf("%+v", s)
	}
}

func rec(typ, code uint16, v int32) []byte {
	b := make([]byte, gamepad.EvdevRecordSize)
	binary.LittleEndian.PutUint16(b[16:], typ)
	binary.LittleEndian.PutUint16(b[18:], code)
	binary.LittleEndian.PutUint32(b[20:], uint32(v))
	return b
}

func TestEvdev(t *testing.T) {
	info := gamepad.EvdevInfo{Bus: 3, Vendor: 0x45e, Product: 0x2d1, Version: 0x203, Keys: []uint16{0x131, 0x130},
		Abs: []gamepad.EvdevAxis{{Code: 0, Min: -32768, Max: 32767}, {Code: 2, Min: 0, Max: 1023}, {Code: 17, Min: -1, Max: 1}}}
	if info.GUID() != "030000005e040000d102000003020000" {
		t.Fatalf("GUID %s", info.GUID())
	}
	var stream []byte
	for _, r := range [][]byte{rec(1, 0x130, 1), rec(3, 0, 32767), rec(3, 2, 512), rec(3, 17, -1)} {
		stream = append(stream, r...)
	}
	ev, err := gamepad.ParseEvdevEvents(stream)
	if err != nil {
		t.Fatal(err)
	}
	pad := gamepad.NewEvdev(info, nil, gamepad.DeadZones{})
	if got := pad.FeedAll(ev); len(got) != 0 || pad.State().Down(gamepad.South) {
		t.Fatal("changes must wait for SYN_REPORT")
	}
	changes := pad.Feed(gamepad.EvdevEvent{})
	s := pad.State()
	if len(changes) != 4 || !s.Down(gamepad.South) || !s.Down(gamepad.DPadUp) || s.Axis(gamepad.LeftX) != 1 || math.Abs(s.Axis(gamepad.LeftTrigger)-512.0/1023) > 1e-9 {
		t.Errorf("%v %+v", changes, s)
	}
	// SYN_DROPPED discards the rest of the packet.
	pad.Feed(gamepad.EvdevEvent{Code: 3})
	pad.Feed(gamepad.EvdevEvent{Type: 1, Code: 0x131, Value: 1})
	if pad.Feed(gamepad.EvdevEvent{}) != nil || pad.State().Down(gamepad.East) {
		t.Error("a dropped packet must not apply")
	}
	if _, err := gamepad.ParseEvdevEvents(stream[:30]); !errors.Is(err, gamepad.ErrTruncatedEvents) {
		t.Errorf("truncated: %v", err)
	}
}

func TestPads(t *testing.T) {
	var p gamepad.Pads
	a, ev, _ := p.Connect("A", true, false)
	if len(ev) != 1 || ev[0].Kind != gamepad.Connected {
		t.Fatal(ev)
	}
	ev, _ = p.SetButton(a, gamepad.North, true)
	if len(ev) != 1 || ev[0].Button != gamepad.North || ev[0].Pad != a {
		t.Fatal(ev)
	}
	if ev, _ = p.SetButton(a, gamepad.North, true); len(ev) != 0 {
		t.Error("an unchanged button must make no event")
	}
	if _, err := p.SetAxis(99, gamepad.LeftX, 1); !errors.Is(err, gamepad.ErrNoPad) {
		t.Error(err)
	}
}

func ExampleParseMapping() {
	m, err := gamepad.ParseMapping("030000005e040000d102000003020000,Xbox One,a:b0,leftx:a0,platform:Linux,")
	fmt.Println(err, m.Name(), m.GUID())
	s := m.Apply(gamepad.Report{Buttons: []bool{true}, Axes: []float64{-0.5}})
	fmt.Println(s.Down(gamepad.South), s.Axis(gamepad.LeftX))
	// Output:
	// <nil> Xbox One 030000005e040000d102000003020000
	// true -0.5
}

func ExampleDecodeXInput() {
	s := gamepad.DecodeXInput(gamepad.XInputReport{Buttons: 0x2000, ThumbLY: 32767}, gamepad.DeadZones{})
	fmt.Println(s.Down(gamepad.East), s.Axis(gamepad.LeftY))
	// Output: true -1
}

func FuzzParseMapping(f *testing.F) {
	f.Add(xbox)
	f.Add("0300000000000000000000000000abcd,P,lefttrigger:+a2~,dpup:h0.1,-leftx:b3,")
	f.Fuzz(func(t *testing.T, s string) {
		m, err := gamepad.ParseMapping(s)
		if err != nil {
			return
		}
		m.Apply(gamepad.Report{Buttons: []bool{true}, Axes: []float64{1, math.NaN()}, Hats: []uint8{255}})
		for range m.Buttons() {
		}
		for range m.Axes() {
		}
	})
}

func FuzzDatabaseAddText(f *testing.F) {
	f.Add("# c\n" + xbox + "\n\r\nbad\n")
	f.Fuzz(func(t *testing.T, s string) {
		db := gamepad.NewDatabase("Linux")
		n, _ := db.AddText(s)
		if db.Len() > n {
			t.Fatalf("len %d > added %d", db.Len(), n)
		}
		db.Find("030000005e040000d102000003020000")
	})
}

func FuzzEvdev(f *testing.F) {
	f.Add([]byte{}, true)
	f.Add(append(rec(1, 0x130, 1), rec(0, 0, 0)...), false)
	m, _ := gamepad.ParseMapping(xbox)
	f.Fuzz(func(t *testing.T, stream []byte, mapped bool) {
		info := gamepad.EvdevInfo{Keys: []uint16{0x130, 0x131, 0x220}, Abs: []gamepad.EvdevAxis{{Code: 0, Min: 5, Max: 5}, {Code: 2, Min: 0, Max: 1023}, {Code: 16, Min: -1, Max: 1}, {Code: 17, Min: -1, Max: 1}}}
		var mm *gamepad.Mapping
		if mapped {
			mm = m
		}
		pad := gamepad.NewEvdev(info, mm, gamepad.DeadZones{Stick: 0.2, Trigger: 0.1})
		ev, _ := gamepad.ParseEvdevEvents(stream)
		pad.FeedAll(ev)
		s := pad.State()
		for a := gamepad.Axis(0); a < gamepad.NumAxes; a++ {
			if v := s.Axis(a); v != v || v > 1 || v < -1 {
				t.Fatalf("axis %v out of range: %v", a, v)
			}
		}
	})
}

func FuzzDecodeXInput(f *testing.F) {
	f.Add(uint16(0xffff), uint8(255), uint8(0), int16(-32768), int16(32767), int16(0), int16(1), 0.2, 0.1)
	f.Fuzz(func(t *testing.T, b uint16, lt, rt uint8, lx, ly, rx, ry int16, sz, tz float64) {
		s := gamepad.DecodeXInput(gamepad.XInputReport{b, lt, rt, lx, ly, rx, ry}, gamepad.DeadZones{Stick: sz, Trigger: tz})
		for a := gamepad.Axis(0); a < gamepad.NumAxes; a++ {
			if v := s.Axis(a); v != v || v > 1 || v < -1 {
				t.Fatalf("axis %v out of range: %v", a, v)
			}
		}
	})
}

func BenchmarkParseMapping(b *testing.B) {
	if _, err := gamepad.ParseMapping(xbox); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		gamepad.ParseMapping(xbox)
	}
}

func BenchmarkApply(b *testing.B) {
	m, _ := gamepad.ParseMapping(xbox)
	r := gamepad.Report{Buttons: []bool{true, false, false, false, false, false, false, true}, Axes: []float64{0.25, 0, -1, 0, 0, 1}, Hats: []uint8{1}}
	if !m.Apply(r).Down(gamepad.South) {
		b.Fatal("not applied")
	}
	b.ReportAllocs()
	for b.Loop() {
		m.Apply(r)
	}
}

func BenchmarkDecodeXInput(b *testing.B) {
	r := gamepad.XInputReport{Buttons: 0x1001, ThumbLX: 20000, ThumbLY: 20000, LeftTrigger: 200}
	dz := gamepad.DeadZones{Stick: 0.24, Trigger: 0.12}
	b.ReportAllocs()
	for b.Loop() {
		gamepad.DecodeXInput(r, dz)
	}
}

func BenchmarkEvdevPacket(b *testing.B) {
	info := gamepad.EvdevInfo{Keys: []uint16{0x130}, Abs: []gamepad.EvdevAxis{{Code: 0, Min: -32768, Max: 32767}, {Code: 1, Min: -32768, Max: 32767}}}
	m, _ := gamepad.ParseMapping(xbox)
	pad := gamepad.NewEvdev(info, m, gamepad.DeadZones{Stick: 0.2})
	pkt := []gamepad.EvdevEvent{{Type: 1, Code: 0x130, Value: 1}, {Type: 3, Code: 0, Value: 12000}, {Type: 3, Code: 1, Value: -9000}, {}}
	b.ReportAllocs()
	i := int32(0)
	for b.Loop() {
		i++
		pkt[1].Value = 12000 + i%100
		pad.FeedAll(pkt)
	}
}

func BenchmarkDatabaseAddText(b *testing.B) {
	var text string
	for i := range 500 {
		text += fmt.Sprintf("0300%04x5e040000d102000003020000,Pad %d,a:b0,b:b1,leftx:a0,lefty:a1,dpup:h0.1,platform:Linux,\n", i, i)
	}
	b.ReportAllocs()
	for b.Loop() {
		db := gamepad.NewDatabase("Linux")
		if n, _ := db.AddText(text); n != 500 {
			b.Fatal(n)
		}
	}
}
