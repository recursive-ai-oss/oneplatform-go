package dragdrop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func picture(t testing.TB) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	img.SetNRGBA(1, 0, color.NRGBA{0, 255, 0, 128})
	img.SetNRGBA(0, 1, color.NRGBA{0, 0, 255, 255})
	img.SetNRGBA(1, 1, color.NRGBA{10, 20, 30, 0})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pixels(t *testing.T, data []byte) []color.NRGBA {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var out []color.NRGBA
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			out = append(out, color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA))
		}
	}
	return out
}

// header is a BITMAPINFOHEADER.
func header(w, h int32, depth uint16, compression, colors uint32) []byte {
	b := make([]byte, infoHeader)
	le := binary.LittleEndian
	le.PutUint32(b, infoHeader)
	le.PutUint32(b[4:], uint32(w))
	le.PutUint32(b[8:], uint32(h))
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], depth)
	le.PutUint32(b[16:], compression)
	le.PutUint32(b[32:], colors)
	return b
}

func TestDIB(t *testing.T) {
	dib, err := PNGToDIBV5(picture(t), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	// Bottom row first, blue green red alpha.
	if len(dib) != v5Header+16 || !bytes.Equal(dib[v5Header:v5Header+4], []byte{255, 0, 0, 255}) {
		t.Fatalf("%d %v", len(dib), dib[v5Header:])
	}
	back, err := DIBToPNG(dib, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := pixels(t, picture(t))
	for i, c := range pixels(t, back) {
		if c != want[i] && (c.A != 0 || want[i].A != 0) {
			t.Errorf("pixel %d: %v, want %v", i, c, want[i])
		}
	}
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	for name, b := range map[string][]byte{
		"24 bit":      append(header(2, 1, 24, biRGB, 0), 0, 0, 255, 255, 0, 0, 0, 0),
		"32 bit top":  append(header(2, -1, 32, biRGB, 0), 0, 0, 255, 0, 255, 0, 0, 0),
		"565":         append(header(2, 1, 16, biBitfields, 0), 0, 0xf8, 0, 0, 0xe0, 7, 0, 0, 0x1f, 0, 0, 0, 0, 0xf8, 0x1f, 0),
		"1 bit table": append(header(2, 1, 1, biRGB, 2), 0, 0, 255, 0, 255, 0, 0, 0, 0x40, 0, 0, 0),
		"8 bit table": append(header(2, 1, 8, biRGB, 2), 0, 0, 255, 0, 255, 0, 0, 0, 0, 1, 0, 0),
	} {
		out, err := DIBToPNG(b, 1<<20)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if p := pixels(t, out); len(p) != 2 || p[0] != red || p[1] != blue {
			t.Errorf("%s: %v", name, p)
		}
	}
	for name, b := range map[string][]byte{
		"huge":          header(1<<30, 1<<30, 32, biRGB, 0),
		"short":         header(100, 100, 32, biRGB, 0),
		"run length":    append(header(1, 1, 8, 1, 2), make([]byte, 16)...),
		"no such color": append(header(1, 1, 8, biRGB, 1), 0, 0, 0, 0, 9, 0, 0, 0),
		"tiny":          {40},
	} {
		if _, err := DIBToPNG(b, 1<<20); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	if _, err := PNGToDIBV5(picture(t), v5Header+15); err == nil {
		t.Error("a picture over the limit was converted")
	}
}

func FuzzDIB(f *testing.F) {
	dib, _ := PNGToDIBV5(picture(f), 1<<20)
	f.Add(dib)
	f.Add(append(header(2, 1, 8, biRGB, 2), 0, 0, 255, 0, 255, 0, 0, 0, 0, 1, 0, 0))
	f.Fuzz(func(t *testing.T, b []byte) {
		DIBToPNG(b, 1<<16)
	})
}
