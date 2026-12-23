package dragdrop

// The data layouts of the Windows clipboard formats a drag or the clipboard
// carries. They are
// here, and not with the system calls, so they can be tested and fuzzed on
// any system.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"unicode/utf16"
)

const dropFilesHeader = 20 // DROPFILES: offset, point, non-client flag, wide flag

// DropFiles builds a CF_HDROP block: a DROPFILES header and a list of UTF-16
// paths ended by an empty one.
func DropFiles(paths []string) []byte {
	b := make([]byte, dropFilesHeader)
	binary.LittleEndian.PutUint32(b, dropFilesHeader)
	binary.LittleEndian.PutUint32(b[16:], 1) // wide characters
	for _, p := range paths {
		b = append(b, UTF16Bytes(p)...)
	}
	return append(b, 0, 0)
}

// ParseDropFiles reads the paths of a CF_HDROP block, at most 4096. A block
// of single-byte paths is read only where they are ASCII.
func ParseDropFiles(b []byte) []string {
	if len(b) < dropFilesHeader {
		return nil
	}
	at := binary.LittleEndian.Uint32(b)
	if at < dropFilesHeader || uint64(at) > uint64(len(b)) {
		return nil
	}
	wide := binary.LittleEndian.Uint32(b[16:]) != 0
	var out []string
	for rest := b[at:]; len(out) < maxURIs; {
		var s string
		if wide {
			s, rest = cutUTF16(rest)
		} else {
			n := bytes.IndexByte(rest, 0)
			if n < 0 {
				break
			}
			s, rest = string(rest[:n]), rest[n+1:]
			if bytes.ContainsFunc([]byte(s), func(r rune) bool { return r >= 0x80 }) {
				continue
			}
		}
		if s == "" {
			break
		}
		out = append(out, s)
	}
	return out
}

// UTF16Bytes is s as NUL-terminated little-endian UTF-16.
func UTF16Bytes(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return append(b, 0, 0)
}

// UTF16String reads little-endian UTF-16 up to the first NUL or the end.
func UTF16String(b []byte) string {
	s, _ := cutUTF16(b)
	return s
}

func cutUTF16(b []byte) (string, []byte) {
	var u []uint16
	for len(b) >= 2 {
		c := binary.LittleEndian.Uint16(b)
		b = b[2:]
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return string(utf16.Decode(u)), b
}

// CFHTML wraps a fragment in the "HTML Format" clipboard format, whose header
// gives byte offsets into the whole
// (https://learn.microsoft.com/windows/win32/dataxchg/html-clipboard-format).
func CFHTML(fragment []byte) []byte {
	const header = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	const before, after = "<html><body>\r\n<!--StartFragment-->", "<!--EndFragment-->\r\n</body></html>"
	start := len(fmt.Sprintf(header, 0, 0, 0, 0))
	from := start + len(before)
	to := from + len(fragment)
	b := fmt.Appendf(nil, header, start, to+len(after), from, to)
	b = append(b, before...)
	b = append(b, fragment...)
	return append(b, after...)
}

// ParseCFHTML returns the fragment of an "HTML Format" block, or false when
// its offsets do not fit it.
func ParseCFHTML(b []byte) ([]byte, bool) {
	// The offsets stand in the header lines, before the markup.
	head := b
	if i := bytes.IndexByte(head, '<'); i >= 0 {
		head = head[:i]
	}
	offset := func(key string) (int, bool) {
		i := bytes.Index(head, []byte(key+":"))
		if i < 0 {
			return 0, false
		}
		s := b[i+len(key)+1:]
		n := 0
		for n < len(s) && n < 20 && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		v, err := strconv.Atoi(string(s[:n]))
		return v, err == nil
	}
	from, ok1 := offset("StartFragment")
	to, ok2 := offset("EndFragment")
	if !ok1 || !ok2 || from < 0 || to < from || to > len(b) {
		return nil, false
	}
	return b[from:to], true
}
