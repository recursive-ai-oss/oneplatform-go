package media

import "fmt"

// The matrices that take gamma-corrected R'G'B' to Y'CbCr, by their luma
// weights for red and blue (ITU-R BT.601, BT.709, BT.2020 and SMPTE 240M).
var (
	bt601 = colorMatrix{0.299, 0.114}
	bt709 = colorMatrix{0.2126, 0.0722}
)

type colorMatrix struct{ kr, kb float64 }

// picture is a decoded 4:2:0 picture in memory of the decoder: a plane of luma
// and one of interleaved Cb and Cr, of 8-bit samples or, when deep, of 16-bit
// little-endian words that hold 10 bits or more at the top.
type picture struct {
	y, uv             []byte
	yStride, uvStride int
	width, height     int
	// left and top crop the planes to the picture.
	left, top  int
	deep, full bool
	matrix     colorMatrix
}

// convert writes the picture into f as BGRA.
func (p *picture) convert(f *Frame) error {
	w, h := p.width, p.height
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide || p.left < 0 || p.top < 0 || p.left > maxSide || p.top > maxSide {
		return fmt.Errorf("%w: a picture of %d by %d", ErrDamaged, w, h)
	}
	bytes := 1
	if p.deep {
		bytes = 2
	}
	right, bottom := p.left+w, p.top+h
	if p.yStride < right*bytes || p.uvStride < (right+1)/2*2*bytes ||
		len(p.y) < p.yStride*(bottom-1)+right*bytes || len(p.uv) < p.uvStride*((bottom-1)/2)+(right+1)/2*2*bytes {
		return fmt.Errorf("%w: a picture's planes are too small", ErrDamaged)
	}
	f.resize(w, h)

	// The scale of the samples as 8-bit values: the whole range, or the
	// studio range of 16 to 235 for luma and 16 to 240 for chroma.
	yBlack, yScale, cScale := 0.0, 1.0, 1.0
	if !p.full {
		yBlack, yScale, cScale = 16, 255.0/219, 255.0/224
	}
	if p.deep {
		// 10-bit samples are four times as fine.
		yBlack, yScale, cScale = yBlack*4, yScale/4, cScale/4
		if p.full {
			yScale, cScale = 255.0/1023, 255.0/1023
		}
	}
	mid := int32(128)
	if p.deep {
		mid = 512
	}
	kr, kb := p.matrix.kr, p.matrix.kb
	kg := 1 - kr - kb
	const one = 1 << 16
	fix := func(v float64) int32 {
		if v < 0 {
			return int32(v*one - 0.5)
		}
		return int32(v*one + 0.5)
	}
	yk, black := fix(yScale), int32(yBlack)
	rv := fix(2 * (1 - kr) * cScale)
	gu := fix(-2 * (1 - kb) * kb / kg * cScale)
	gv := fix(-2 * (1 - kr) * kr / kg * cScale)
	bu := fix(2 * (1 - kb) * cScale)
	sample := func(b []byte, i int) int32 {
		if p.deep {
			return (int32(b[2*i]) | int32(b[2*i+1])<<8) >> 6
		}
		return int32(b[i])
	}
	for row := range h {
		sy := p.top + row
		luma := p.y[sy*p.yStride:]
		chroma := p.uv[sy/2*p.uvStride:]
		dst := f.Pix[row*w*4 : (row+1)*w*4]
		for col := range w {
			sx := p.left + col
			y := (sample(luma, sx)-black)*yk + one/2
			u := sample(chroma, sx&^1) - mid
			v := sample(chroma, sx|1) - mid
			d := dst[col*4 : col*4+4 : col*4+4]
			d[0] = clamp8((y + bu*u) >> 16)
			d[1] = clamp8((y + gu*u + gv*v) >> 16)
			d[2] = clamp8((y + rv*v) >> 16)
			d[3] = 255
		}
	}
	return nil
}

func clamp8(v int32) byte { return byte(min(max(v, 0), 255)) }

// resize makes f hold a picture of w by h, keeping its memory when it can.
func (f *Frame) resize(w, h int) {
	n := w * h * 4
	if cap(f.Pix) < n {
		f.Pix = make([]byte, n)
	}
	f.Pix, f.Width, f.Height = f.Pix[:n], w, h
}
