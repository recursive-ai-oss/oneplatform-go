package xcursor

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// file builds a cursor file with one w x w picture per nominal size.
func file(sizes ...uint32) []byte {
	le := binary.LittleEndian
	b := []byte("Xcur")
	for _, v := range []uint32{16, 0x10000, uint32(len(sizes))} {
		b = le.AppendUint32(b, v)
	}
	at := uint32(16 + 12*len(sizes))
	for _, s := range sizes {
		for _, v := range []uint32{imageType, s, at} {
			b = le.AppendUint32(b, v)
		}
		at += imageHeader + s*s*4
	}
	for _, s := range sizes {
		for _, v := range []uint32{imageHeader, imageType, s, 1, s, s, 1, 2, 0} {
			b = le.AppendUint32(b, v)
		}
		b = append(b, make([]byte, s*s*4)...)
	}
	return b
}

func TestLoadFollowsInheritsAndAliases(t *testing.T) {
	dir := t.TempDir()
	write := func(path string, b []byte) {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mine/index.theme", []byte("[Icon Theme]\nInherits=mine,../up, base\n"))
	write("base/cursors/hand2", file(24, 48))
	t.Setenv("XCURSOR_THEME", "mine")
	t.Setenv("XCURSOR_PATH", dir)
	img, ok := FromEnv().Load("pointer", 40)
	if !ok || img.Width != 48 || img.HotX != 1 || img.HotY != 2 || len(img.Pix) != 48*48*4 {
		t.Fatalf("%v %+v", ok, img)
	}
	if _, ok := FromEnv().Load("text", 24); ok {
		t.Fatal("a shape the theme lacks was found")
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(file(2, 3))
	f.Fuzz(func(t *testing.T, b []byte) {
		img, err := Decode(b, 24)
		if err == nil && (len(img.Pix) != img.Width*img.Height*4 || img.HotX > img.Width || img.HotY > img.Height) {
			t.Fatalf("%+v", img)
		}
	})
}
