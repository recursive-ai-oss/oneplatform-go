package media

import (
	"encoding/binary"
	"io"
)

// gaplessFrames is how many frames of sound an MP3 file says it holds once the
// encoder's delay and padding are taken off: the frame count of the Xing or
// Info header and the two lengths of the LAME extension after it. It is 0
// when the file does not say.
func gaplessFrames(src io.ReaderAt) int64 {
	off := int64(0)
	var id3 [10]byte
	if n, _ := src.ReadAt(id3[:], 0); n == len(id3) && string(id3[:3]) == "ID3" {
		// The size is four bytes of seven bits; a footer adds ten.
		off = 10 + int64(id3[6]&0x7f)<<21 + int64(id3[7]&0x7f)<<14 + int64(id3[8]&0x7f)<<7 + int64(id3[9]&0x7f)
		if id3[5]&0x10 != 0 {
			off += 10
		}
	}
	// The first frame: its header, side information and the tag.
	var b [4 + 32 + 8 + 4 + 4 + 100 + 4 + 24]byte
	n, _ := src.ReadAt(b[:], off)
	// A Layer III frame header (ISO/IEC 11172-3, 2.4.1.3).
	if n < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 || b[1]&0x06 != 0x02 {
		return 0
	}
	first, mono := b[1]&0x18 == 0x18, b[3]&0xc0 == 0xc0 // MPEG-1, one channel
	at, perFrame := 4+32, int64(1152)
	switch {
	case first && mono:
		at = 4 + 17
	case !first && !mono:
		at, perFrame = 4+17, 576
	case !first:
		at, perFrame = 4+9, 576
	}
	if b[1]&1 == 0 {
		at += 2 // a checksum
	}
	if n < at+8 || string(b[at:at+4]) != "Xing" && string(b[at:at+4]) != "Info" {
		return 0
	}
	flags := binary.BigEndian.Uint32(b[at+4:])
	at += 8
	if flags&1 == 0 || n < at+4 {
		return 0
	}
	frames := int64(binary.BigEndian.Uint32(b[at:]))
	// The frame count, byte count, seek table and quality, as flagged.
	for i, length := range []int{4, 4, 100, 4} {
		if flags&(1<<i) != 0 {
			at += length
		}
	}
	// The extension is nine bytes of encoder name, then at 21 bytes the delay
	// and padding, twelve bits each.
	if at+24 > n || b[at] == 0 {
		return 0
	}
	delay := int64(b[at+21])<<4 | int64(b[at+22])>>4
	padding := int64(b[at+22]&0x0f)<<8 | int64(b[at+23])
	return max(frames*perFrame-delay-padding, 0)
}
