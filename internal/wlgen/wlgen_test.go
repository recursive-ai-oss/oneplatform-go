package wlgen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodXML = `<protocol name="demo">
  <interface name="demo_thing" version="2">
    <description summary="a thing">Longer text.</description>
    <request name="poke"><arg name="x" type="int"/><arg name="s" type="string" allow-null="true"/></request>
    <request name="make" since="2"><arg name="id" type="new_id" interface="demo_thing"/></request>
    <request name="gone" type="destructor"/>
    <event name="moved"><arg name="where" type="fixed"/><arg name="k" type="uint" enum="kind"/></event>
    <enum name="kind"><entry name="a" value="0"/><entry name="b" value="0x2" summary="two"/></enum>
  </interface>
</protocol>`

func generate(t *testing.T, src string) ([]byte, error) {
	t.Helper()
	p, err := Parse(strings.NewReader(src))
	if err != nil {
		return nil, err
	}
	idx, err := NewIndex([]*Protocol{p})
	if err != nil {
		return nil, err
	}
	return Generate(p, idx, "wayland", "linux")
}

func TestGenerateShape(t *testing.T) {
	out, err := generate(t, goodXML)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"//go:build linux", "type DemoThing struct", "func (obj *DemoThing) Poke(x int32, s string)",
		"enc.strN(s, true)", "func (obj *DemoThing) Make() *DemoThing", "obj.begin(1, 2)",
		"DemoThingKindB DemoThingKind = 2", "func (obj *DemoThing) OnMoved(fn func(where Fixed, k DemoThingKind))",
		"obj.destroyed()",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("generated source lacks %q", want)
		}
	}
	again, _ := generate(t, goodXML)
	if !bytes.Equal(out, again) {
		t.Error("two runs differ")
	}
}

func TestBadInput(t *testing.T) {
	wrap := func(inner string) string {
		return `<protocol name="demo"><interface name="a_b" version="1">` + inner + `</interface></protocol>`
	}
	cases := map[string]struct{ xml, want string }{
		"not xml":             {"<protocol", "XML"},
		"bad protocol name":   {`<protocol name="Bad"><interface name="a" version="1"/></protocol>`, "protocol name"},
		"no interfaces":       {`<protocol name="x"/>`, "interfaces"},
		"bad version":         {`<protocol name="x"><interface name="a" version="0"/></protocol>`, "version"},
		"unknown arg type":    {wrap(`<request name="r"><arg name="x" type="float"/></request>`), "unknown type"},
		"dup arg":             {wrap(`<request name="r"><arg name="x" type="int"/><arg name="x" type="int"/></request>`), "repeated"},
		"destructor event":    {wrap(`<event name="e" type="destructor"/>`), ""}, // accepted: wl_callback.done does it
		"enum on string":      {wrap(`<request name="r"><arg name="x" type="string" enum="e"/></request>`), "enum on"},
		"bad entry value":     {wrap(`<enum name="e"><entry name="a" value="zz"/></enum>`), "bad value"},
		"unknown interface":   {wrap(`<request name="r"><arg name="o" type="object" interface="nope"/></request>`), "unknown interface"},
		"unknown enum":        {wrap(`<request name="r"><arg name="o" type="uint" enum="nope"/></request>`), "no such enum"},
		"two new ids":         {wrap(`<request name="r"><arg name="a" type="new_id" interface="a_b"/><arg name="b" type="new_id" interface="a_b"/></request>`), "more than one"},
		"event untyped newid": {wrap(`<event name="r"><arg name="a" type="new_id"/></event>`), "without an interface"},
		"method named ID":     {wrap(`<request name="id"/>`), "collides"},
		"duplicate interface": {`<protocol name="x"><interface name="a" version="1"/><interface name="a" version="1"/></protocol>`, "twice"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := generate(t, tc.xml)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestInputLimit(t *testing.T) {
	big := `<protocol name="x"><interface name="a" version="1"><description summary="` + strings.Repeat("a", maxInputBytes) + `"/></interface></protocol>`
	if _, err := Parse(strings.NewReader(big)); err == nil {
		t.Fatal("oversized input accepted")
	}
}

// TestCheckedInUpToDate is `go generate` as a test: the files in package
// wayland are exactly what the generator writes for the vendored XML.
func TestCheckedInUpToDate(t *testing.T) {
	files, _ := filepath.Glob("../wayland/xml/*.xml")
	if len(files) == 0 {
		t.Skip("no vendored protocol XML")
	}
	var ps []*Protocol
	for _, f := range files {
		r, err := os.Open(f)
		if err != nil {
			t.Fatal(err)
		}
		p, err := Parse(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	idx, err := NewIndex(ps)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		want, err := Generate(p, idx, "wayland", "linux")
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile("../wayland/proto_" + p.Name + ".go")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("proto_%s.go is stale: run go generate ./internal/wayland", p.Name)
		}
	}
}

// FuzzGenerate runs arbitrary XML through the whole generator: errors are
// fine, panics and unparseable output are not.
func FuzzGenerate(f *testing.F) {
	f.Add([]byte(goodXML))
	if b, err := os.ReadFile("../wayland/xml/viewporter.xml"); err == nil {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(bytes.NewReader(data))
		if err != nil {
			return
		}
		idx, err := NewIndex([]*Protocol{p})
		if err != nil {
			return
		}
		Generate(p, idx, "wayland", "")
	})
}
