package sysinput

import (
	"context"
	"errors"
	"fmt"
	"recursiveai.org/go/oneplatform/event"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/dbus"
	"recursiveai.org/go/oneplatform/keys"
)

// recorder is a backend that writes down what it is asked.
type recorder struct{ log []string }

func (r *recorder) name() Backend { return XTest }
func (r *recorder) moveTo(_ context.Context, x, y int) error {
	r.log = append(r.log, fmt.Sprint("to ", x, ",", y))
	return nil
}
func (r *recorder) moveBy(_ context.Context, x, y int) error {
	r.log = append(r.log, fmt.Sprint("by ", x, ",", y))
	return nil
}
func (r *recorder) button(_ context.Context, b event.Button, d bool) error {
	r.log = append(r.log, fmt.Sprint("button ", b, d))
	return nil
}
func (r *recorder) scroll(_ context.Context, x, y int) error {
	r.log = append(r.log, fmt.Sprint("scroll ", x, ",", y))
	return nil
}
func (r *recorder) key(_ context.Context, k keys.Key, d bool) error {
	r.log = append(r.log, fmt.Sprint("key ", k, d))
	return nil
}
func (r *recorder) typeText(_ context.Context, s string) error {
	r.log = append(r.log, "text "+s)
	return nil
}
func (r *recorder) close() error { return nil }

func TestClickAtMovesFirst(t *testing.T) {
	r := &recorder{}
	in := &Sender{b: r}
	if err := in.ClickAt(context.Background(), 5, 6, event.ButtonRight); err != nil {
		t.Fatal(err)
	}
	want := "to 5,6|button right true|button right false"
	if got := strings.Join(r.log, "|"); got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestArgumentsAreChecked(t *testing.T) {
	in := &Sender{b: &recorder{}}
	ctx := context.Background()
	for name, err := range map[string]error{
		"empty text":   in.TypeText(ctx, ""),
		"bad utf8":     in.TypeText(ctx, "a\xffb"),
		"control char": in.TypeText(ctx, "a\x01"),
		"unknown key":  in.Key(ctx, keys.KeyUnknown, true),
		"bad button":   in.Button(ctx, event.Button(9), true),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if err := in.TypeText(ctx, "line\n\tTab é€"); err != nil {
		t.Errorf("plain text refused: %v", err)
	}
}

func TestClosedInput(t *testing.T) {
	in := &Sender{b: &recorder{}}
	in.Close()
	in.Close()
	if err := in.MoveBy(context.Background(), 1, 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

func TestKeysym(t *testing.T) {
	for r, want := range map[rune]uint32{'a': 'a', '~': '~', 'é': 0xe9, '€': 0x010020ac, '日': 0x01000000 | '日', '\n': 0xff0d, '\t': 0xff09} {
		if got, ok := keysymOf(r); !ok || got != want {
			t.Errorf("keysymOf(%q) = %#x, %v; want %#x", r, got, ok, want)
		}
	}
	for _, r := range []rune{0, 0x1f, 0x7f, 0x9f, 0xd800, 0x110000} {
		if _, ok := keysymOf(r); ok {
			t.Errorf("keysymOf(%U) accepted", r)
		}
	}
}

func TestParseStreams(t *testing.T) {
	v := dbus.Variant{Sig: "a(ua{sv})", Value: []any{
		dbus.Struct{uint32(42), map[string]dbus.Variant{
			"position": {Sig: "(ii)", Value: dbus.Struct{int32(1280), int32(0)}},
			"size":     {Sig: "(ii)", Value: dbus.Struct{int32(1280), int32(800)}}}},
		dbus.Struct{uint32(7), map[string]dbus.Variant{}},
		"not a stream",
	}}
	s := parseStreams(v)
	if len(s) != 2 || s[0].id != 42 || s[0].x != 1280 || s[0].w != 1280 || s[0].h != 800 || !s[0].hasGeometry || s[1].hasGeometry {
		t.Fatalf("streams = %+v", s)
	}
}

func BenchmarkKeysym(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		keysymOf('€')
	}
}
