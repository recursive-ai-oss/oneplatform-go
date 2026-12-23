package media

// What an MPEG-4 or QuickTime file says about its tracks that the system
// decoders do not all pass on: the rotation in the track header, the exact
// codec and the frame rate (ISO/IEC 14496-12, -14 and -15).

import (
	"encoding/binary"
	"fmt"
	"io"
	"iter"
	"math"
)

const (
	// maxMovie bounds the movie box that is read into memory.
	maxMovie = 64 << 20
	// maxBoxes bounds the walk over one level of boxes.
	maxBoxes = 4096
)

type mp4Track struct {
	codec     string
	rotation  int
	frameRate float64
	// depth is the bits of a video sample.
	depth int
}

type mp4Info struct{ audio, video mp4Track }

// readMP4 describes the first sound and picture tracks of a file of the given
// size. A file that is not of this family, or is damaged, gives what could be
// read: the decoders judge the file.
func readMP4(src io.ReaderAt, size int64) mp4Info {
	info := mp4Info{video: mp4Track{depth: 8}}
	var h [16]byte
	off := int64(0)
	for range maxBoxes {
		n, _ := src.ReadAt(h[:], off)
		if n < 8 {
			break
		}
		length, head := int64(binary.BigEndian.Uint32(h[:])), int64(8)
		switch length {
		case 0:
			length = size - off
		case 1:
			if n < 16 {
				return info
			}
			length, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		if length < head || length > size-off {
			break
		}
		if string(h[4:8]) == "moov" {
			if length-head <= maxMovie {
				moov := make([]byte, length-head)
				if n, _ := src.ReadAt(moov, off+head); n == len(moov) {
					info.movie(moov)
				}
			}
			break
		}
		off += length
	}
	return info
}

// boxes walks the boxes that fill b.
func boxes(b []byte) iter.Seq2[string, []byte] {
	return func(yield func(string, []byte) bool) {
		for i := 0; i < maxBoxes && len(b) >= 8; i++ {
			length, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
			switch {
			case length == 0:
				length = uint64(len(b))
			case length == 1 && len(b) >= 16:
				length, head = binary.BigEndian.Uint64(b[8:]), 16
			}
			if length < head || length > uint64(len(b)) {
				return
			}
			if !yield(string(b[4:8]), b[head:length]) {
				return
			}
			b = b[length:]
		}
	}
}

// child is the first box of a kind in b, nil if there is none.
func child(b []byte, path ...string) []byte {
	for _, want := range path {
		var found []byte
		for kind, body := range boxes(b) {
			if kind == want {
				found = body
				break
			}
		}
		b = found
	}
	return b
}

func (info *mp4Info) movie(moov []byte) {
	seen := map[string]bool{}
	for kind, trak := range boxes(moov) {
		if kind != "trak" {
			continue
		}
		mdia := child(trak, "mdia")
		hdlr := child(mdia, "hdlr")
		if len(hdlr) < 12 {
			continue
		}
		handler := string(hdlr[8:12])
		if seen[handler] || handler != "soun" && handler != "vide" {
			continue
		}
		seen[handler] = true
		stbl := child(mdia, "minf", "stbl")
		if handler == "soun" {
			info.audio.entry(child(stbl, "stsd"), false)
			continue
		}
		info.video.entry(child(stbl, "stsd"), true)
		info.video.rotation = rotation(child(trak, "tkhd"))
		info.video.frameRate = frameRate(child(mdia, "mdhd"), child(stbl, "stts"))
	}
}

// rotation is the quarter turn of a track header's matrix.
func rotation(tkhd []byte) int {
	at := 40
	if len(tkhd) > 0 && tkhd[0] == 1 {
		at = 52
	}
	if len(tkhd) < at+36 {
		return 0
	}
	a := float64(int32(binary.BigEndian.Uint32(tkhd[at:])))
	b := float64(int32(binary.BigEndian.Uint32(tkhd[at+4:])))
	quarter := int(math.Round(math.Atan2(b, a) / (math.Pi / 2)))
	return (quarter + 4) % 4 * 90
}

// frameRate is the samples of a track over their time.
func frameRate(mdhd, stts []byte) float64 {
	at := 12
	if len(mdhd) > 0 && mdhd[0] == 1 {
		at = 20
	}
	if len(mdhd) < at+4 || len(stts) < 8 {
		return 0
	}
	scale := binary.BigEndian.Uint32(mdhd[at:])
	var count, ticks float64
	for e := range min(int(binary.BigEndian.Uint32(stts[4:])&math.MaxInt32), (len(stts)-8)/8) {
		n := float64(binary.BigEndian.Uint32(stts[8+8*e:]))
		count += n
		ticks += n * float64(binary.BigEndian.Uint32(stts[12+8*e:]))
	}
	if ticks == 0 {
		return 0
	}
	return count * float64(scale) / ticks
}

// entry reads the first sample description.
func (t *mp4Track) entry(stsd []byte, video bool) {
	if len(stsd) < 8 {
		return
	}
	for kind, body := range boxes(stsd[8:]) {
		// The fields of a sample entry that come before its own boxes.
		fixed := 78
		if !video {
			fixed = 28
			// QuickTime's sound descriptions of version 1 and 2 are longer.
			if len(body) >= 10 {
				switch binary.BigEndian.Uint16(body[8:]) {
				case 1:
					fixed += 16
				case 2:
					fixed += 36
				}
			}
		}
		var ext []byte
		if len(body) > fixed {
			ext = body[fixed:]
		}
		t.codec = kind
		switch kind {
		case "avc1", "avc3":
			if c := child(ext, "avcC"); len(c) >= 4 {
				t.codec = fmt.Sprintf("%s.%02X%02X%02X", kind, c[1], c[2], c[3])
				// The High 10, 4:2:2 and 4:4:4 profiles.
				if c[1] == 110 || c[1] == 122 || c[1] == 244 {
					t.depth = 10
				}
			}
		case "hvc1", "hev1":
			if c := child(ext, "hvcC"); len(c) >= 18 {
				t.depth = int(c[17]&7) + 8
			}
		case "av01":
			if c := child(ext, "av1C"); len(c) >= 3 && c[2]&0x40 != 0 {
				t.depth = 10
			}
		case "vp09":
			if c := child(ext, "vpcC"); len(c) >= 7 {
				t.depth = int(c[6] >> 4)
			}
		case "mp4a":
			esds := child(ext, "esds")
			if esds == nil {
				esds = child(ext, "wave", "esds")
			}
			t.codec = mpeg4Audio(esds)
		case ".mp3":
			t.codec = "mp3"
		case "fLaC":
			t.codec = "flac"
		case "Opus":
			t.codec = "opus"
		}
		return
	}
}

// mpeg4Audio names the codec of an elementary stream descriptor (ISO/IEC
// 14496-1, 7.2.6).
func mpeg4Audio(esds []byte) string {
	if len(esds) < 4 {
		return "mp4a"
	}
	b := esds[4:]
	// descriptor returns the body of the next one if it has the tag.
	descriptor := func(tag byte) []byte {
		if len(b) < 2 || b[0] != tag {
			return nil
		}
		length, i := 0, 1
		for ; i < len(b) && i <= 4; i++ {
			length = length<<7 | int(b[i]&0x7f)
			if b[i]&0x80 == 0 {
				i++
				break
			}
		}
		return b[i:min(len(b), i+length)]
	}
	es := descriptor(3)
	if len(es) < 3 {
		return "mp4a"
	}
	skip := 3
	if es[2]&0x80 != 0 {
		skip += 2
	}
	if es[2]&0x40 != 0 && len(es) > skip {
		skip += 1 + int(es[skip])
	}
	if es[2]&0x20 != 0 {
		skip += 2
	}
	if len(es) < skip {
		return "mp4a"
	}
	b = es[skip:]
	config := descriptor(4)
	if len(config) < 13 {
		return "mp4a"
	}
	switch config[0] {
	case 0x69, 0x6b:
		return "mp3"
	case 0x40:
		b = config[13:]
		if specific := descriptor(5); len(specific) > 0 {
			object := int(specific[0] >> 3)
			if object == 31 && len(specific) > 1 {
				object = 32 + (int(specific[0]&7)<<3 | int(specific[1]>>5))
			}
			return fmt.Sprintf("mp4a.40.%d", object)
		}
	}
	return fmt.Sprintf("mp4a.%02x", config[0])
}
