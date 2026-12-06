package shell

import (
	"encoding/binary"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
)

// FuzzPortalResults reads what a portal answers (a{sv} dictionaries from the
// bus, untrusted) through the same helpers the services use.
func FuzzPortalResults(f *testing.F) {
	seed, _, _ := dbus.Encode(binary.LittleEndian, "a{sv}", map[string]dbus.Variant{
		"uris":      {Sig: "as", Value: []string{"file:///tmp/a%20b"}},
		"shortcuts": {Sig: "a(sa{sv})", Value: []dbus.Struct{{"id", map[string]dbus.Variant{"trigger_description": {Sig: "s", Value: "Ctrl+A"}}}}},
	})
	f.Add(seed)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		var res map[string]dbus.Variant
		if err := dbus.Decode(binary.LittleEndian, "a{sv}", data, &res); err != nil {
			return
		}
		for _, u := range stringList(res["uris"]) {
			FileURIPath(u)
		}
		boundShortcuts(res["shortcuts"])
		variantString(res["session_handle"].Value)
	})
}

func TestBoundShortcutsReadsTriggers(t *testing.T) {
	v := dbus.Variant{Sig: "a(sa{sv})", Value: []any{dbus.Struct{"k1", []dbus.DictEntry{{Key: "trigger_description", Value: dbus.Variant{Sig: "s", Value: "Ctrl+Alt+K"}}}}}}
	got := boundShortcuts(v)
	if len(got) != 1 || got[0].ID != "k1" || got[0].Trigger != "Ctrl+Alt+K" {
		t.Fatalf("got %+v", got)
	}
	if got := boundShortcuts(dbus.Variant{Value: "junk"}); len(got) != 0 {
		t.Fatalf("junk gave %+v", got)
	}
}
