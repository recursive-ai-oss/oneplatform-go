// Package xcursor reads the user's cursor theme: Xcursor files found as the
// freedesktop icon theme specification lays them out. The file format is
// described in Xcursor(3). Theme files are untrusted input.
package xcursor

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Image is one cursor picture: premultiplied ARGB in little-endian words.
type Image struct {
	Width, Height int
	HotX, HotY    int
	Pix           []byte // Width*Height*4 bytes
}

const (
	maxFile     = 16 << 20
	maxEntries  = 4096
	maxSide     = 512
	maxThemes   = 32 // themes followed through Inherits
	maxIndex    = 64 << 10
	imageType   = 0xfffd0002
	imageHeader = 36
)

var errFormat = errors.New("xcursor: not a cursor file")

// Decode returns the picture of the file whose nominal size is closest to
// size; of an animated cursor, the first frame.
func Decode(b []byte, size int) (*Image, error) {
	le := binary.LittleEndian
	if len(b) < 16 || string(b[:4]) != "Xcur" {
		return nil, errFormat
	}
	head, n := int64(le.Uint32(b[4:])), int(le.Uint32(b[12:]))
	if head < 16 || head > int64(len(b)) || n < 0 || n > maxEntries || int64(n)*12 > int64(len(b))-head {
		return nil, errFormat
	}
	best, bestDiff := -1, int64(0)
	for i := range n {
		t := b[int(head)+i*12:]
		if le.Uint32(t) != imageType {
			continue
		}
		diff := int64(le.Uint32(t[4:])) - int64(size)
		if diff < 0 {
			diff = -diff
		}
		// The first of equally near pictures is the first frame.
		if best < 0 || diff < bestDiff {
			best, bestDiff = int(head)+i*12, diff
		}
	}
	if best < 0 {
		return nil, errFormat
	}
	at := int64(le.Uint32(b[best+8:]))
	if at > int64(len(b))-imageHeader {
		return nil, errFormat
	}
	c := b[at:]
	w, h := le.Uint32(c[16:]), le.Uint32(c[20:])
	x, y := le.Uint32(c[24:]), le.Uint32(c[28:])
	if le.Uint32(c[4:]) != imageType || w == 0 || h == 0 || w > maxSide || h > maxSide || x > w || y > h ||
		int(w*h*4) > len(c)-imageHeader {
		return nil, errFormat
	}
	return &Image{Width: int(w), Height: int(h), HotX: int(x), HotY: int(y),
		Pix: append([]byte(nil), c[imageHeader:imageHeader+w*h*4]...)}, nil
}

// Shapes are the CSS cursor keywords, indexed by their wp_cursor_shape_v1
// number.
var Shapes = [...]string{"", "default", "context-menu", "help", "pointer", "progress", "wait", "cell", "crosshair",
	"text", "vertical-text", "alias", "copy", "move", "no-drop", "not-allowed", "grab", "grabbing", "e-resize",
	"n-resize", "ne-resize", "nw-resize", "s-resize", "se-resize", "sw-resize", "w-resize", "ew-resize", "ns-resize",
	"nesw-resize", "nwse-resize", "col-resize", "row-resize", "all-scroll", "zoom-in", "zoom-out"}

// aliases are the older names themes carry a shape under.
var aliases = map[string][]string{
	"default": {"left_ptr", "arrow"}, "help": {"question_arrow", "whats_this"}, "pointer": {"hand2", "hand1", "pointing_hand"},
	"progress": {"left_ptr_watch", "half-busy"}, "wait": {"watch"}, "cell": {"plus"}, "crosshair": {"cross"},
	"text": {"xterm", "ibeam"}, "alias": {"link", "dnd-link"}, "copy": {"dnd-copy"}, "move": {"fleur", "dnd-move"},
	"no-drop": {"dnd-no-drop", "circle"}, "not-allowed": {"crossed_circle", "forbidden"}, "grab": {"openhand", "hand1"},
	"grabbing": {"closedhand", "fleur"}, "e-resize": {"right_side"}, "n-resize": {"top_side"},
	"ne-resize": {"top_right_corner"}, "nw-resize": {"top_left_corner"}, "s-resize": {"bottom_side"},
	"se-resize": {"bottom_right_corner"}, "sw-resize": {"bottom_left_corner"}, "w-resize": {"left_side"},
	"ew-resize": {"sb_h_double_arrow", "size_hor"}, "ns-resize": {"sb_v_double_arrow", "size_ver"},
	"nesw-resize": {"size_bdiag", "fd_double_arrow"}, "nwse-resize": {"size_fdiag", "bd_double_arrow"},
	"col-resize": {"split_h", "sb_h_double_arrow"}, "row-resize": {"split_v", "sb_v_double_arrow"},
	"all-scroll": {"fleur", "size_all"},
}

// Theme looks shapes up in the user's theme. The environment is read once, by
// [FromEnv].
type Theme struct {
	name string
	dirs []string // the folders that hold themes
}

// FromEnv is the theme XCURSOR_THEME names, found along XCURSOR_PATH or the
// standard icon folders.
func FromEnv() Theme {
	t := Theme{name: os.Getenv("XCURSOR_THEME")}
	if t.name == "" {
		t.name = "default"
	}
	home, _ := os.UserHomeDir()
	if p := os.Getenv("XCURSOR_PATH"); p != "" {
		for _, d := range filepath.SplitList(p) {
			if rest, ok := strings.CutPrefix(d, "~/"); ok {
				d = filepath.Join(home, rest)
			}
			t.dirs = append(t.dirs, d)
		}
		return t
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" && home != "" {
		data = filepath.Join(home, ".local", "share")
	}
	if data != "" {
		t.dirs = append(t.dirs, filepath.Join(data, "icons"))
	}
	if home != "" {
		t.dirs = append(t.dirs, filepath.Join(home, ".icons"))
	}
	shared := os.Getenv("XDG_DATA_DIRS")
	if shared == "" {
		shared = "/usr/local/share:/usr/share"
	}
	for _, d := range filepath.SplitList(shared) {
		t.dirs = append(t.dirs, filepath.Join(d, "icons"))
	}
	t.dirs = append(t.dirs, "/usr/share/pixmaps")
	return t
}

// Load returns the picture of a CSS cursor keyword nearest to size pixels,
// looking through the theme and those it inherits.
func (t Theme) Load(shape string, size int) (*Image, bool) {
	names := append([]string{shape}, aliases[shape]...)
	queue, seen := []string{t.name}, map[string]bool{}
	for len(queue) > 0 && len(seen) < maxThemes {
		theme := queue[0]
		queue = queue[1:]
		// A theme name is one folder, never a path.
		if seen[theme] || theme == "" || theme == "." || theme == ".." || strings.ContainsRune(theme, '/') {
			continue
		}
		seen[theme] = true
		for _, name := range names {
			for _, dir := range t.dirs {
				if b, ok := read(filepath.Join(dir, theme, "cursors", name), maxFile); ok {
					if img, err := Decode(b, size); err == nil {
						return img, true
					}
				}
			}
		}
		for _, dir := range t.dirs {
			if b, ok := read(filepath.Join(dir, theme, "index.theme"), maxIndex); ok {
				queue = append(queue, inherits(b)...)
				break
			}
		}
	}
	return nil, false
}

// read returns a regular file of at most limit bytes.
func read(path string, limit int64) ([]byte, bool) {
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit))
	return b, err == nil
}

func inherits(index []byte) []string {
	for _, line := range strings.Split(string(index), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "Inherits" {
			continue
		}
		fields := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' })
		return fields[:min(len(fields), maxThemes)]
	}
	return nil
}

// Arrow is a small arrow for a system with no cursor theme at all, so the
// pointer never disappears.
func Arrow() *Image {
	rows := []string{"#", "##", "#.#", "#..#", "#...#", "#....#", "#.....#", "#......#", "#.......#",
		"#........#", "#.....####", "#..#..#", "#.# #..#", "##  #..#", "#    #..#", "     #..#", "      ##"}
	img := &Image{Width: 16, Height: len(rows)}
	img.Pix = make([]byte, img.Width*img.Height*4)
	for y, row := range rows {
		for x, c := range row {
			v := uint32(0)
			switch c {
			case '#':
				v = 0xff000000
			case '.':
				v = 0xffffffff
			}
			binary.LittleEndian.PutUint32(img.Pix[(y*img.Width+x)*4:], v)
		}
	}
	return img
}
