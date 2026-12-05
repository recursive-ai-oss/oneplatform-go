package wlgen

import (
	"bytes"
	"io"
	"strings"
	"unicode"
)

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

// doc flattens a description into comment lines: the summary, then the body
// with per-line indentation removed.
func doc(d *xmlDesc) string {
	if d == nil {
		return ""
	}
	var lines []string
	if s := strings.TrimSpace(d.Summary); s != "" {
		lines = append(lines, strings.Join(strings.Fields(cleanLine(s)), " "))
	}
	body := strings.Split(strings.TrimSpace(d.Text), "\n")
	var out []string
	for _, l := range body {
		out = append(out, cleanLine(strings.TrimSpace(l)))
	}
	text := strings.Join(out, "\n")
	text = strings.TrimSpace(text)
	if text != "" {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, strings.Split(text, "\n")...)
	}
	return strings.Join(lines, "\n")
}

// cleanLine drops control characters so a description cannot break out of a
// comment line.
func cleanLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
}
