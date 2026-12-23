package media

import (
	"errors"
	"testing"
)

func TestConvert(t *testing.T) {
	// Red as each matrix and range encodes it (ITU-R BT.601 and BT.709).
	for name, p := range map[string]picture{
		"601":       {y: []byte{81, 81, 81, 81}, uv: []byte{90, 240}, matrix: bt601},
		"709":       {y: []byte{63, 63, 63, 63}, uv: []byte{102, 240}, matrix: bt709},
		"709 full":  {y: []byte{54, 54, 54, 54}, uv: []byte{99, 255}, matrix: bt709, full: true},
		"709 10bit": {y: []byte{0, 63, 0, 63, 0, 63, 0, 63}, uv: []byte{0x80, 102, 0, 240}, matrix: bt709, deep: true},
	} {
		p.width, p.height, p.yStride, p.uvStride = 2, 2, len(p.y)/2, len(p.uv)
		var f Frame
		if err := p.convert(&f); err != nil {
			t.Fatal(name, err)
		}
		if b, g, r, a := f.Pix[12], f.Pix[13], f.Pix[14], f.Pix[15]; b > 2 || g > 2 || r < 253 || a != 255 {
			t.Error(name, r, g, b, a)
		}
		p.uv = p.uv[:1]
		if err := p.convert(&f); !errors.Is(err, ErrDamaged) {
			t.Error(name, "short plane:", err)
		}
	}
}
