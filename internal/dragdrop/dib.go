package dragdrop

// The device independent bitmaps of the CF_DIB and CF_DIBV5 clipboard formats:
// a header, masks or a color table, then rows of pixels, each padded to four
// bytes (https://learn.microsoft.com/windows/win32/gdi/bitmap-storage).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math/bits"
)

const (
	infoHeader = 40  // BITMAPINFOHEADER
	v5Header   = 124 // BITMAPV5HEADER

	biRGB       = 0
	biBitfields = 3
)

var (
	errBitmap = errors.New("dragdrop: not a bitmap this library reads")
	errLarge  = errors.New("dragdrop: the picture is too large")
)

// PNGToDIBV5 converts a PNG file to a CF_DIBV5 block: 32 bits a pixel with an
// alpha mask, bottom row first. The block is at most max bytes.
func PNGToDIBV5(data []byte, max int) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	w, h := cfg.Width, cfg.Height
	if w <= 0 || h <= 0 || w > (max-v5Header)/4/h {
		return nil, errLarge
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	pix := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(pix, pix.Rect, img, img.Bounds().Min, draw.Src)
	b := make([]byte, v5Header+4*w*h)
	le := binary.LittleEndian
	for at, v := range map[int]uint32{0: v5Header, 4: uint32(w), 8: uint32(h), 16: biBitfields, 20: uint32(4 * w * h),
		40: 0x00ff0000, 44: 0x0000ff00, 48: 0x000000ff, 52: 0xff000000,
		56:  0x73524742, // LCS_sRGB
		108: 4,          // LCS_GM_IMAGES
	} {
		le.PutUint32(b[at:], v)
	}
	le.PutUint16(b[12:], 1)
	le.PutUint16(b[14:], 32)
	for y := range h {
		row := b[v5Header+4*w*(h-1-y):]
		src := pix.Pix[y*pix.Stride:]
		for x := range w {
			p := src[4*x : 4*x+4]
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = p[2], p[1], p[0], p[3]
		}
	}
	return b, nil
}

// DIBToPNG converts a CF_DIB or CF_DIBV5 block to a PNG file. Uncompressed and
// bit-field bitmaps are read, not run-length encoded ones. The decoded picture
// takes at most max bytes.
func DIBToPNG(b []byte, max int) ([]byte, error) {
	le := binary.LittleEndian
	if len(b) < infoHeader {
		return nil, errBitmap
	}
	head := int64(le.Uint32(b))
	width, height := int64(int32(le.Uint32(b[4:]))), int64(int32(le.Uint32(b[8:])))
	depth, compression := int(le.Uint16(b[14:])), le.Uint32(b[16:])
	topDown := height < 0
	if topDown {
		height = -height
	}
	if head < infoHeader || head > int64(len(b)) || width <= 0 || height <= 0 {
		return nil, errBitmap
	}
	if width > int64(max/4)/height {
		return nil, errLarge
	}
	w, h := int(width), int(height)
	switch {
	case compression == biRGB && (depth == 1 || depth == 4 || depth == 8 || depth == 16 || depth == 24 || depth == 32):
	case compression == biBitfields && (depth == 16 || depth == 32):
	default:
		return nil, errBitmap
	}
	stride := (int64(w)*int64(depth) + 31) / 32 * 4
	at := head
	// Red, green, blue and alpha.
	var masks [4]uint32
	switch {
	case compression == biBitfields:
		if head == infoHeader {
			at += 12
		}
		if len(b) < 52 {
			return nil, errBitmap
		}
		masks = [4]uint32{le.Uint32(b[40:]), le.Uint32(b[44:]), le.Uint32(b[48:])}
		if head >= 56 {
			masks[3] = le.Uint32(b[52:])
		}
	case depth == 16:
		masks = [4]uint32{0x7c00, 0x03e0, 0x001f}
	case depth == 32:
		masks = [4]uint32{0x00ff0000, 0x0000ff00, 0x000000ff}
	}
	// The color table, which a deeper bitmap may carry as a hint.
	colors := int64(le.Uint32(b[32:]))
	if colors == 0 && depth <= 8 {
		colors = 1 << depth
	}
	if colors > 256 || at+4*colors > int64(len(b)) {
		return nil, errBitmap
	}
	table := b[at : at+4*colors]
	at += 4 * colors
	// Windows writes three masks again after a long header when it makes one
	// bitmap format from another.
	if compression == biBitfields && head > infoHeader && int64(len(b))-at == stride*int64(h)+12 {
		at += 12
	}
	if stride*int64(h) > int64(len(b))-at {
		return nil, errBitmap
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var alpha byte
	for y := range h {
		line := h - 1 - y
		if topDown {
			line = y
		}
		row := b[at+stride*int64(line):][:stride]
		out := img.Pix[y*img.Stride:][:4*w]
		for x := range w {
			p := out[4*x : 4*x+4]
			p[3] = 255
			switch depth {
			case 24:
				p[0], p[1], p[2] = row[3*x+2], row[3*x+1], row[3*x]
			case 16, 32:
				var v uint32
				if depth == 16 {
					v = uint32(le.Uint16(row[2*x:]))
				} else {
					v = le.Uint32(row[4*x:])
				}
				for c := range 3 {
					p[c] = channel(v, masks[c])
				}
				if masks[3] != 0 {
					p[3] = channel(v, masks[3])
					alpha |= p[3]
				}
			default:
				per := 8 / depth
				i := int(row[x/per]>>(8-depth*(x%per+1))) & (1<<depth - 1)
				if i >= int(colors) {
					return nil, errBitmap
				}
				p[0], p[1], p[2] = table[4*i+2], table[4*i+1], table[4*i]
			}
		}
	}
	// An alpha channel that is zero everywhere was never filled in.
	if masks[3] != 0 && alpha == 0 {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// channel is the part of v under mask, scaled to eight bits.
func channel(v, mask uint32) byte {
	if mask == 0 {
		return 0
	}
	shift := bits.TrailingZeros32(mask)
	top := uint64(mask >> shift)
	return byte((uint64((v&mask)>>shift)*255 + top/2) / top)
}
