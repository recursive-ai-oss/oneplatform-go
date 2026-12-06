package shell_test

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
)

func asErr[T error](err error, target *T) bool { return errors.As(err, target) }
func isErr(err, target error) bool             { return errors.Is(err, target) }
func contains(s, sub string) bool              { return strings.Contains(s, sub) }

// layoutNode mirrors the (ia{sv}av) a GetLayout reply holds.
type layoutNode struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

func variantOf(v dbus.Variant) string { s, _ := v.Value.(string); return s }

// nodeOf reads a layout child received as a dynamic variant: a structure of
// the id, the property dictionary and the child variants.
func nodeOf(tb testing.TB, v dbus.Variant) (id int32, props map[string]dbus.Variant, kids []dbus.Variant) {
	tb.Helper()
	st, ok := v.Value.(dbus.Struct)
	if !ok || len(st) != 3 {
		tb.Fatalf("layout child is %#v", v.Value)
	}
	id, _ = st[0].(int32)
	props = map[string]dbus.Variant{}
	if es, ok := st[1].([]dbus.DictEntry); ok {
		for _, e := range es {
			vv, _ := e.Value.(dbus.Variant)
			props[e.Key.(string)] = vv
		}
	}
	for _, k := range st[2].([]any) {
		kids = append(kids, k.(dbus.Variant))
	}
	return
}

func portalApp(id string) dbus.PortalApp { return dbus.PortalApp{ID: id, Name: id} }
