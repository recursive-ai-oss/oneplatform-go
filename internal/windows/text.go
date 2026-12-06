package windows

import (
	"strings"
	"unicode/utf16"
)

// maxClipText bounds the text moved through the clipboard, in UTF-8 bytes.
const maxClipText = 4 << 20

// decodeUTF16Text reads little-endian UTF-16 up to the first NUL and returns
// "" when the UTF-8 form would exceed the limit. Lone surrogates become U+FFFD.
func decodeUTF16Text(raw []byte) string {
	n := len(raw) / 2
	u := make([]uint16, 0, min(n, 1<<20))
	for i := 0; i < n; i++ {
		v := uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
		if v == 0 {
			break
		}
		u = append(u, v)
	}
	s := strings.ReplaceAll(string(utf16.Decode(u)), "\r\n", "\n")
	if len(s) > maxClipText {
		return ""
	}
	return s
}

// toCRLF writes line breaks the way Windows text on the clipboard has them:
// every bare LF becomes CR LF (CF_UNICODETEXT convention).
func toCRLF(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}
