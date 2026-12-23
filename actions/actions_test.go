package actions_test

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"recursiveai.org/go/oneplatform/event"
	"strings"
	"testing"

	"recursiveai.org/go/oneplatform/actions"
	"recursiveai.org/go/oneplatform/gamepad"
	"recursiveai.org/go/oneplatform/keys"
)

func newMap(t testing.TB) *actions.Map {
	t.Helper()
	m := actions.New()
	err := m.Context("play", func(c *actions.ContextBuilder) {
		c.Button("jump", actions.Key(keys.KeySpace), actions.Pad(gamepad.South))
		c.Vector("move", actions.Wasd, actions.LeftStick)
		c.Axis("steer", actions.Pair(actions.Key(keys.KeyA), actions.Key(keys.KeyD)), actions.PadAxis(gamepad.LeftX, 1))
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestEdgesAndShortPress(t *testing.T) {
	m := newMap(t)
	jump, err := m.Action("jump")
	if err != nil {
		t.Fatal(err)
	}
	m.Observe(actions.KeyEvent(keys.KeySpace, true))
	m.Update(800, 600)
	if !jump.Held() || !jump.Pressed() || jump.Released() {
		t.Fatalf("first frame: held=%v pressed=%v released=%v", jump.Held(), jump.Pressed(), jump.Released())
	}
	m.Update(800, 600)
	if !jump.Held() || jump.Pressed() {
		t.Fatal("second frame must be held without a new press")
	}
	m.Observe(actions.KeyEvent(keys.KeySpace, false))
	m.Update(800, 600)
	if jump.Held() || !jump.Released() {
		t.Fatal("release edge missing")
	}
	// A press that starts and ends inside one frame still counts.
	m.Observe(actions.KeyEvent(keys.KeySpace, true))
	m.Observe(actions.KeyEvent(keys.KeySpace, false))
	m.Update(800, 600)
	if jump.Held() || !jump.Pressed() || !jump.Released() {
		t.Fatal("press shorter than a frame was lost")
	}
}

func TestVectorDiagonalIsUnitLength(t *testing.T) {
	m := newMap(t)
	m.Observe(actions.KeyEvent(keys.KeyW, true))
	m.Observe(actions.KeyEvent(keys.KeyD, true))
	m.Update(1, 1)
	x, y := m.Vector("move")
	if math.Abs(x-math.Sqrt2/2) > 1e-9 || math.Abs(y+math.Sqrt2/2) > 1e-9 {
		t.Fatalf("vector = %v, %v", x, y)
	}
}

func TestDeadZoneRescale(t *testing.T) {
	m := newMap(t)
	m.Observe(actions.PadConnectedEvent(0))
	m.Observe(actions.PadAxisEvent(0, gamepad.LeftX, 0.5))
	m.Update(1, 1)
	if v := m.Value("steer"); math.Abs(v-0.35/0.85) > 1e-9 {
		t.Fatalf("steer = %v", v)
	}
	m.Observe(actions.PadAxisEvent(0, gamepad.LeftX, 0.1))
	m.Update(1, 1)
	if v := m.Value("steer"); v != 0 {
		t.Fatalf("inside the dead zone: %v", v)
	}
}

func TestRebindAndFileRoundTrip(t *testing.T) {
	m := newMap(t)
	var got actions.RebindResult
	m.OnRebind = func(r actions.RebindResult) { got = r }
	if err := m.BeginRebind("jump", 0, 0, actions.Allow); err != nil {
		t.Fatal(err)
	}
	if !m.Observe(actions.KeyEvent(keys.KeyJ, true)) {
		t.Fatal("capture did not swallow the key")
	}
	if got.Source != actions.Key(keys.KeyJ) || got.Canceled {
		t.Fatalf("result = %+v", got)
	}
	path := filepath.Join(t.TempDir(), "nested", "bindings.txt")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	want := m.ToText()
	m.ResetAll()
	res, err := m.Load(path)
	if err != nil || res.Applied != 1 || len(res.Problems) != 0 {
		t.Fatalf("Load = %+v, %v", res, err)
	}
	if m.ToText() != want || !strings.Contains(want, "jump = key:J | pad:South") {
		t.Fatalf("text = %q", m.ToText())
	}
}

func TestErrors(t *testing.T) {
	m := newMap(t)
	if _, err := m.Action("jmup"); !errors.Is(err, actions.ErrUnknownAction) {
		t.Fatalf("typo: %v", err)
	}
	if err := m.Context("bad", func(c *actions.ContextBuilder) { c.Button("x", actions.Wasd) }); !errors.Is(err, actions.ErrWrongShape) {
		t.Fatalf("shape: %v", err)
	}
	if _, ok := m.Lookup("x"); ok {
		t.Fatal("a failed context must declare nothing")
	}
	if err := m.Context("1x", nil); !errors.Is(err, actions.ErrInvalidName) {
		t.Fatalf("name: %v", err)
	}
	r := m.LoadText(strings.Repeat("x", actions.MaxFileSize+1))
	if r.Applied != 0 || len(r.Problems) != 1 {
		t.Fatalf("oversize: %+v", r)
	}
}

func TestParseRoundTrip(t *testing.T) {
	for _, b := range []actions.Binding{actions.Wasd, actions.Arrows, actions.DPad, actions.LeftStick, actions.RightStick,
		actions.Single(actions.Wheel(-1, true)), actions.Single(actions.Touch(actions.RegionBottom)),
		actions.Pair(actions.PadAxis(gamepad.RightTrigger, -1), actions.Mouse(event.ButtonBack))} {
		got, err := actions.ParseBinding(b.String())
		if err != nil || got != b {
			t.Errorf("%s: %v %v", b, got, err)
		}
	}
}

func FuzzParseBinding(f *testing.F) {
	for _, s := range []string{"key:Space", "pair(key:A,key:D)", "quad(key:A,key:D,key:W,key:S)", "stick:left", "none", "quad()", "axis:LeftX-"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		b, err := actions.ParseBinding(s)
		if err != nil {
			return
		}
		if again, err := actions.ParseBinding(b.String()); err != nil || again != b {
			t.Fatalf("%q -> %q does not parse back", s, b)
		}
	})
}

func FuzzLoadText(f *testing.F) {
	f.Add("oneplatform-bindings 1\njump = key:J | pad:South\nmove = stick:left\n")
	f.Add("jump =\n= key:A\n#c\nsteer = pair(key:A\n")
	f.Fuzz(func(t *testing.T, s string) {
		m := newMap(t)
		m.LoadText(s)
		// What the map writes, it reads back to the same text.
		text := m.ToText()
		m2 := newMap(t)
		if r := m2.LoadText(text); len(r.Problems) != 0 || m2.ToText() != text {
			t.Fatalf("own text did not load: %q -> %+v", text, r)
		}
	})
}

func BenchmarkUpdate(b *testing.B) {
	m := newMap(b)
	m.Observe(actions.PadConnectedEvent(0))
	m.Observe(actions.KeyEvent(keys.KeyW, true))
	b.ReportAllocs()
	for b.Loop() {
		m.Observe(actions.PadAxisEvent(0, gamepad.LeftX, 0.7))
		m.Update(800, 600)
	}
}

func Example() {
	m := actions.New()
	_ = m.Context("play", func(c *actions.ContextBuilder) {
		c.Vector("move", actions.Wasd, actions.LeftStick)
		c.Button("jump", actions.Key(keys.KeySpace), actions.Pad(gamepad.South))
	})
	jump, _ := m.Action("jump")
	m.Observe(actions.KeyEvent(keys.KeySpace, true))
	m.Observe(actions.KeyEvent(keys.KeyD, true))
	m.Update(800, 600)
	x, y := m.Vector("move")
	fmt.Println(jump.Pressed(), x, y)
	// Output: true 1 0
}

func TestContextOffReleasesOnce(t *testing.T) {
	m := newMap(t)
	m.Observe(actions.KeyEvent(keys.KeySpace, true))
	m.Update(800, 600)
	if err := m.SetActive(); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		m.Update(800, 600)
		if m.Held("jump") || m.Pressed("jump") || m.Released("jump") != want {
			t.Fatalf("update %d: held=%v pressed=%v released=%v", i, m.Held("jump"), m.Pressed("jump"), m.Released("jump"))
		}
	}
}
