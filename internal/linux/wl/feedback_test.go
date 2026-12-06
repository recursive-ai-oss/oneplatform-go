//go:build linux

package wl

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"
)

const (
	fourccAR24 = 0x34325241
	fourccXR24 = 0x34325258
	fourccAB30 = 0x30334241
)

// A round as a compositor sends it: format table, main device, a scan-out
// tranche for another device, then the main device's tranche.
func TestFeedbackRound(t *testing.T) {
	var tab []byte
	for _, e := range []DmabufFormat{{fourccXR24, 0}, {fourccXR24, 0x0100000000000001}, {fourccAR24, 0}, {fourccAB30, 0x0300000000000002}} {
		tab = binary.LittleEndian.AppendUint32(tab, e.Fourcc)
		tab = append(tab, 0, 0, 0, 0)
		tab = binary.LittleEndian.AppendUint64(tab, e.Modifier)
	}
	main, other := []byte{226, 0, 0, 0, 0, 0, 0, 0}, []byte{226, 1, 0, 0, 0, 0, 0, 0}
	idx := func(n ...uint16) (b []byte) {
		for _, v := range n {
			b = binary.LittleEndian.AppendUint16(b, v)
		}
		return
	}
	var d feedbackDecoder
	d.setTable(bytes.NewReader(tab), uint32(len(tab)))
	d.mainDevice(main)
	d.targetDevice(other)
	d.flags(1)
	d.formats(idx(2))
	d.trancheDone()
	d.targetDevice(main)
	d.flags(0)
	d.formats(idx(1, 0, 3, 9)) // 9 is past the table and ignored
	d.trancheDone()
	fb := d.finish()
	if !bytes.Equal(fb.MainDevice, main) || len(fb.Tranches) != 2 || fb.Tranches[0].Flags != 1 || len(fb.Tranches[1].Formats) != 3 {
		t.Fatalf("feedback = %+v", fb)
	}
	got := fb.MainDeviceFormats()
	want := []DmabufFormat{{fourccXR24, 0x0100000000000001}, {fourccXR24, 0}, {fourccAB30, 0x0300000000000002}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("main device formats = %+v, want %+v", got, want)
	}
	// With no tranche on the main device every tranche counts.
	fb.MainDevice = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	if got := fb.MainDeviceFormats(); len(got) != 4 || got[0] != (DmabufFormat{fourccAR24, 0}) {
		t.Fatalf("fallback formats = %+v", got)
	}
	// The next round starts empty: nothing of the first leaks into it.
	d.mainDevice(main)
	d.targetDevice(main)
	d.formats(idx(0))
	d.trancheDone()
	if fb := d.finish(); len(fb.Tranches) != 1 || len(fb.Tranches[0].Formats) != 1 {
		t.Fatalf("second round = %+v", fb)
	}
}

// Version 3: a format without modifier events has the implicit modifier; a
// modifier repeated is listed once.
func TestV3Events(t *testing.T) {
	var v v3Formats
	v.addFormat(fourccXR24)
	v.addFormat(fourccAR24)
	v.addModifier(fourccAR24, 0)
	v.addModifier(fourccAR24, 0x0100000000000001)
	v.addModifier(fourccAR24, 0)
	want := []DmabufFormat{{fourccXR24, modInvalid}, {fourccAR24, 0}, {fourccAR24, 0x0100000000000001}}
	if got := v.list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %+v", got)
	}
}

// A feedback stream that never ends its tranches stays bounded.
func TestFeedbackBounds(t *testing.T) {
	var d feedbackDecoder
	d.table = []DmabufFormat{{fourccXR24, 0}}
	idx := make([]byte, 2*(maxTrancheEnts+5000))
	for i := 0; i < 3*maxTranches; i++ {
		d.formats(idx)
		d.trancheDone()
	}
	fb := d.finish()
	if len(fb.Tranches) > maxTranches {
		t.Fatalf("%d tranches kept", len(fb.Tranches))
	}
	for _, tr := range fb.Tranches {
		if len(tr.Formats) > maxTrancheEnts {
			t.Fatalf("%d formats in a tranche", len(tr.Formats))
		}
	}
}

// Feedback events in any order and with any bytes never panic or grow
// without bound.
func FuzzFeedback(f *testing.F) {
	f.Add([]byte{0, 0, 1, 0, 2, 0, 3, 0}, []byte{226, 0, 0, 0, 0, 0, 0, 0}, uint32(1))
	f.Fuzz(func(t *testing.T, idx, dev []byte, fl uint32) {
		var d feedbackDecoder
		d.setTable(bytes.NewReader(append(append([]byte(nil), idx...), idx...)), uint32(2*len(idx)))
		for i := 0; i < 3; i++ {
			d.mainDevice(dev)
			d.targetDevice(dev)
			d.flags(fl)
			d.formats(idx)
			d.trancheDone()
		}
		fb := d.finish()
		if len(fb.MainDeviceFormats()) > maxDmabufFormats {
			t.Fatal("unbounded")
		}
	})
}
