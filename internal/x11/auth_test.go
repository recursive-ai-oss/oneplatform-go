package x11

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDisplay(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Display
		bad  bool
	}{
		{":0", Display{Number: 0}, false},
		{":12.1", Display{Number: 12, Screen: 1}, false},
		{"unix:3", Display{Host: "unix", Number: 3}, false},
		{"host/unix:4.2", Display{Host: "unix", Number: 4, Screen: 2}, false},
		{"example.org:10", Display{Host: "example.org", Number: 10}, false},
		{"[::1]:1", Display{Host: "::1", Number: 1}, false},
		{"nocolon", Display{}, true},
		{":x", Display{}, true},
		{":1.y", Display{}, true},
		{":99999", Display{}, true},
	} {
		got, err := ParseDisplay(tc.in)
		if (err != nil) != tc.bad || (!tc.bad && got != tc.want) {
			t.Errorf("ParseDisplay(%q) = %+v, %v; want %+v (bad=%v)", tc.in, got, err, tc.want, tc.bad)
		}
	}
}

func TestXauthorityRoundTripAndMatching(t *testing.T) {
	cookie := bytes.Repeat([]byte{7}, 16)
	other := bytes.Repeat([]byte{9}, 16)
	var f []byte
	f = AppendXauthority(f, AuthEntry{Family: FamilyLocal, Address: []byte("otherhost"), Number: "0", Name: "MIT-MAGIC-COOKIE-1", Data: other})
	f = AppendXauthority(f, AuthEntry{Family: FamilyLocal, Address: []byte("thishost"), Number: "1", Name: "MIT-MAGIC-COOKIE-1", Data: other})
	f = AppendXauthority(f, AuthEntry{Family: FamilyLocal, Address: []byte("thishost"), Number: "0", Name: "XDM-AUTHORIZATION-1", Data: other})
	f = AppendXauthority(f, AuthEntry{Family: FamilyLocal, Address: []byte("thishost"), Number: "0", Name: "MIT-MAGIC-COOKIE-1", Data: cookie})
	es, err := ParseXauthority(bytes.NewReader(f))
	if err != nil || len(es) != 4 {
		t.Fatalf("parse = %d entries, %v", len(es), err)
	}
	e, ok := matchAuth(es, Display{Number: 0}, "thishost")
	if !ok || !bytes.Equal(e.Data, cookie) {
		t.Errorf("match = %+v, %v", e, ok)
	}
	if _, ok := matchAuth(es, Display{Number: 5}, "thishost"); ok {
		t.Error("display 5 should not match")
	}
	wild := AppendXauthority(nil, AuthEntry{Family: FamilyWild, Name: "MIT-MAGIC-COOKIE-1", Data: cookie})
	es, _ = ParseXauthority(bytes.NewReader(wild))
	if _, ok := matchAuth(es, Display{Number: 8}, "x"); !ok {
		t.Error("a wild entry with no number matches any display")
	}
}

func TestXauthorityMalformed(t *testing.T) {
	good := AppendXauthority(nil, AuthEntry{Family: FamilyLocal, Address: []byte("h"), Number: "0", Name: "MIT-MAGIC-COOKIE-1", Data: make([]byte, 16)})
	for n := 1; n < len(good); n++ {
		es, err := ParseXauthority(bytes.NewReader(good[:n]))
		if err == nil || len(es) != 0 {
			t.Fatalf("a file cut at %d bytes parsed as %d entries, %v", n, len(es), err)
		}
	}
	// A field length that claims more than the file holds.
	if _, err := ParseXauthority(bytes.NewReader([]byte{1, 0, 0xff, 0xff, 'a'})); err == nil {
		t.Error("overlong field accepted")
	}
	// Entry count and size limits.
	var big []byte
	for range maxAuthorityEntries + 1 {
		big = AppendXauthority(big, AuthEntry{Family: FamilyWild})
	}
	if es, err := ParseXauthority(bytes.NewReader(big)); err == nil || len(es) != maxAuthorityEntries {
		t.Errorf("entry limit: %d entries, %v", len(es), err)
	}
	if _, err := ParseXauthority(strings.NewReader(strings.Repeat("\x00", maxAuthorityBytes+1))); err == nil {
		t.Error("oversized file accepted")
	}
}

// The xauth tool is the independent writer of the format: what it stores
// must parse, and what we write it must list.
func TestXauthorityAgainstXauthTool(t *testing.T) {
	bin, err := exec.LookPath("xauth")
	if err != nil {
		t.Skip("xauth is not installed")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "Xauthority")
	run := func(args ...string) string {
		cmd := exec.Command(bin, append([]string{"-f", file}, args...)...)
		cmd.Env = []string{"HOME=" + dir}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("xauth %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("add", "unix:7", "MIT-MAGIC-COOKIE-1", "00112233445566778899aabbccddeeff")
	run("add", "127.0.0.1:8", "MIT-MAGIC-COOKIE-1", "ffeeddccbbaa99887766554433221100")
	f, _ := os.Open(file)
	defer f.Close()
	es, err := ParseXauthority(f)
	if err != nil || len(es) != 2 {
		t.Fatalf("parse of xauth's file = %+v, %v", es, err)
	}
	want := []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88, 0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff}
	want[0] = 0x00
	found := false
	for _, e := range es {
		if e.Number == "7" && e.Name == "MIT-MAGIC-COOKIE-1" && bytes.Equal(e.Data, want) {
			found = true
		}
	}
	if !found {
		t.Errorf("display 7 entry not found in %+v", es)
	}
	// xauth stores a loopback TCP name as the local host's entry.
	if e, ok := matchAuth(es, Display{Number: 8}, string(es[1].Address)); ok && e.Number != "8" {
		t.Errorf("display 8 entry = %+v", e)
	}
	// A TCP display matches an Internet-family entry by address.
	inet, _ := ParseXauthority(bytes.NewReader(AppendXauthority(nil, AuthEntry{Family: FamilyInternet, Address: []byte{192, 0, 2, 7},
		Number: "3", Name: "MIT-MAGIC-COOKIE-1", Data: want})))
	if _, ok := matchAuth(inet, Display{Host: "192.0.2.7", Number: 3}, "h"); !ok {
		t.Error("internet entry not matched for a TCP display")
	}
	if _, ok := matchAuth(inet, Display{Host: "192.0.2.8", Number: 3}, "h"); ok {
		t.Error("internet entry matched another address")
	}
	// Our writer, listed by xauth.
	out := AppendXauthority(nil, AuthEntry{Family: FamilyWild, Number: "21", Name: "MIT-MAGIC-COOKIE-1", Data: want})
	file2 := filepath.Join(dir, "ours")
	os.WriteFile(file2, out, 0o600)
	cmd := exec.Command(bin, "-f", file2, "list")
	cmd.Env = []string{"HOME=" + dir}
	b, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(b), "MIT-MAGIC-COOKIE-1  00112233445566778899aabbccddeeff") {
		t.Errorf("xauth list of our file: %q, %v", b, err)
	}
}
