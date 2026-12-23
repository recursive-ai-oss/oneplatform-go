package placement_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/oneplatform/placement"
)

func TestPopupDefaults(t *testing.T) {
	got := placement.Below(placement.Rect{X: 100, Y: 60, Width: 40, Height: 20}, placement.Size{Width: 50, Height: 30}).Solve()
	if want := (placement.Rect{X: 100, Y: 80, Width: 50, Height: 30}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPopupAdjustments(t *testing.T) {
	work := &placement.Rect{Width: 200, Height: 150}
	tests := []struct {
		name string
		p    placement.Popup
		want placement.Rect
	}{
		{"slide right overflow", placement.Popup{AnchorRect: placement.Rect{X: 160, Y: 20, Width: 30, Height: 10}, Size: placement.Size{Width: 50, Height: 30},
			Anchor: placement.BottomRight, Gravity: placement.BottomRight, Adjust: placement.SlideX, Constraint: work}, placement.Rect{X: 150, Y: 30, Width: 50, Height: 30}},
		{"flip keeps original offset", placement.Popup{AnchorRect: placement.Rect{X: 150, Y: 20, Width: 40, Height: 20}, Size: placement.Size{Width: 50, Height: 30},
			Anchor: placement.BottomRight, Gravity: placement.BottomRight, Offset: placement.Point{X: 3, Y: 4}, Adjust: placement.FlipX, Constraint: work}, placement.Rect{X: 103, Y: 44, Width: 50, Height: 30}},
		{"flip rejected when flipped is constrained", placement.Popup{AnchorRect: placement.Rect{X: 40, Y: 20, Width: 20, Height: 20}, Size: placement.Size{Width: 60, Height: 30},
			Anchor: placement.Right, Gravity: placement.Right, Adjust: placement.FlipX, Constraint: &placement.Rect{Width: 100, Height: 150}}, placement.Rect{X: 60, Y: 15, Width: 60, Height: 30}},
		{"resize", placement.Popup{AnchorRect: placement.Rect{X: 150, Y: 120, Width: 20, Height: 10}, Size: placement.Size{Width: 60, Height: 60},
			Anchor: placement.BottomRight, Gravity: placement.BottomRight, Adjust: placement.ResizeX | placement.ResizeY, Constraint: work}, placement.Rect{X: 170, Y: 130, Width: 30, Height: 20}},
		{"no adjustment leaves it constrained", placement.Popup{AnchorRect: placement.Rect{X: 170, Y: 140, Width: 20, Height: 10}, Size: placement.Size{Width: 50, Height: 30},
			Anchor: placement.BottomRight, Gravity: placement.BottomRight, Constraint: work}, placement.Rect{X: 190, Y: 150, Width: 50, Height: 30}},
		{"larger than the area slides to its start", placement.Popup{Size: placement.Size{Width: 300, Height: 10}, Anchor: placement.BottomLeft,
			Gravity: placement.BottomRight, Adjust: placement.SlideX, Constraint: work}, placement.Rect{X: 0, Y: 0, Width: 300, Height: 10}},
	}
	for _, tc := range tests {
		if got := tc.p.Solve(); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestWindowText(t *testing.T) {
	for _, s := range []string{"100,80,1280x720,maximized", "-,-,800x600,fullscreen", "-1920,-40,640x480,normal"} {
		w, err := placement.ParseWindow(s)
		if err != nil || w.Format() != s {
			t.Errorf("%q: %+v %v %q", s, w, err, w.Format())
		}
	}
	for _, s := range []string{"", "1,2,3x4", "1,2,0x4,normal", "1,2,70000x4,normal", "+1,2,10x4,normal", "-,2,10x4,normal", "99999999999,2,10x4,normal", "1,2,10x4,normal,x", "1,2,10X4,normal"} {
		if _, err := placement.ParseWindow(s); !errors.Is(err, placement.ErrInvalidPlacement) {
			t.Errorf("%q: err = %v", s, err)
		}
	}
}

func TestClampTo(t *testing.T) {
	screens := []placement.Rect{{Width: 1920, Height: 1080}, {X: 1920, Width: 1280, Height: 1024}}
	tests := []struct{ in, want placement.Window }{
		{placement.Window{X: -700, Y: 50, Width: 800, Height: 600, HasPosition: true}, placement.Window{X: -700, Y: 50, Width: 800, Height: 600, HasPosition: true}},
		{placement.Window{X: 5000, Y: 100, Width: 800, Height: 600, HasPosition: true}, placement.Window{X: 2400, Y: 100, Width: 800, Height: 600, HasPosition: true}},
		{placement.Window{X: 10, Y: 10, Width: 4000, Height: 300, HasPosition: true}, placement.Window{X: 0, Y: 10, Width: 1920, Height: 300, HasPosition: true}},
		{placement.Window{Width: 3000, Height: 500, State: placement.Maximized}, placement.Window{Width: 1920, Height: 500, State: placement.Maximized}},
	}
	for _, tc := range tests {
		if got := tc.in.ClampTo(screens); got != tc.want {
			t.Errorf("%+v: got %+v, want %+v", tc.in, got, tc.want)
		}
	}
	w := placement.Window{X: -5000, Y: 7000, Width: 8, Height: 6, HasPosition: true}
	if w.ClampTo(nil) != w {
		t.Error("no screens must leave the placement alone")
	}
}

func TestScale(t *testing.T) {
	s := placement.Scale(1.5)
	if got := s.PhysicalRect(placement.Rect{X: 1, Y: 1, Width: 3, Height: 3}); got != (placement.Rect{X: 2, Y: 2, Width: 4, Height: 4}) {
		t.Errorf("PhysicalRect = %+v", got)
	}
	if placement.Scale(0).Physical(10) != 10 || placement.Scale(2).Logical(7) != 4 {
		t.Error("scale defaults or rounding")
	}
	d := []placement.Screen{{Bounds: placement.Rect{Width: 100, Height: 100}}, {Bounds: placement.Rect{X: 100, Width: 100, Height: 100}}}
	if placement.ScreenAt(d, placement.Point{X: 150, Y: 5}) != 1 || placement.ScreenAt(d, placement.Point{X: -9, Y: 5}) != 0 || placement.ScreenAt(nil, placement.Point{}) != -1 {
		t.Error("DisplayAt")
	}
}

func ExamplePopup_Solve() {
	work := placement.Rect{Width: 200, Height: 150}
	p := placement.Below(placement.Rect{X: 160, Y: 130, Width: 30, Height: 10}, placement.Size{Width: 50, Height: 30})
	p.Adjust = placement.FlipY | placement.SlideX
	p.Constraint = &work
	fmt.Println(p.Solve())
	// Output: {150 100 50 30}
}

func ExampleWindow_ClampTo() {
	saved, _ := placement.ParseWindow("2300,200,800x600,normal") // saved on a monitor that is gone
	fmt.Println(saved.ClampTo([]placement.Rect{{Width: 1920, Height: 1080}}).Format())
	// Output: 1120,200,800x600,normal
}

func FuzzParseWindow(f *testing.F) {
	for _, s := range []string{"100,80,1280x720,maximized", "-,-,1x1,normal", "", ",,,", "1,2,3x4,normal,"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		w, err := placement.ParseWindow(s)
		if err == nil {
			if w2, err := placement.ParseWindow(w.Format()); err != nil || w2 != w {
				t.Fatalf("%q does not round-trip: %+v %+v %v", s, w, w2, err)
			}
		}
	})
}

func FuzzSolveClamp(f *testing.F) {
	f.Add(10, 10, 50, 50, 20, 20, 0, 0, 100, 100)
	f.Fuzz(func(t *testing.T, ax, ay, aw, ah, w, h, cx, cy, cw, ch int) {
		const lim = 1 << 20 // keep sums far from overflow
		for _, v := range []int{ax, ay, aw, ah, w, h, cx, cy, cw, ch} {
			if v > lim || v < -lim {
				t.Skip()
			}
		}
		c := placement.Rect{X: cx, Y: cy, Width: cw, Height: ch}
		p := placement.Popup{AnchorRect: placement.Rect{X: ax, Y: ay, Width: aw, Height: ah}, Size: placement.Size{Width: w, Height: h},
			Anchor: placement.BottomRight, Gravity: placement.BottomRight, Adjust: placement.FlipX | placement.SlideX | placement.ResizeX | placement.FlipY | placement.SlideY | placement.ResizeY, Constraint: &c}
		r := p.Solve()
		if r.Width > w || r.Height > h {
			t.Fatalf("resize grew the popup: %+v", r)
		}
		clampWindow := placement.Window{X: ax, Y: ay, Width: max(w, 1), Height: max(h, 1), HasPosition: true}
		_ = clampWindow.ClampTo([]placement.Rect{c})
	})
}

func BenchmarkPopupSolve(b *testing.B) {
	work := placement.Rect{Width: 1920, Height: 1080}
	p := placement.Below(placement.Rect{X: 1800, Y: 1000, Width: 100, Height: 30}, placement.Size{Width: 300, Height: 400})
	p.Adjust = placement.FlipX | placement.FlipY | placement.SlideX | placement.SlideY | placement.ResizeX | placement.ResizeY
	p.Constraint = &work
	if r := p.Solve(); r.X < 0 || r.Right() > 1920 || r.Bottom() > 1080 {
		b.Fatalf("not constrained: %+v", r)
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = p.Solve()
	}
}

func BenchmarkClampTo(b *testing.B) {
	screens := []placement.Rect{{Width: 1920, Height: 1080}, {X: 1920, Width: 1280, Height: 1024}}
	w := placement.Window{X: 9000, Y: 100, Width: 800, Height: 600, HasPosition: true}
	b.ReportAllocs()
	for b.Loop() {
		_ = w.ClampTo(screens)
	}
}

// Center places a popup like the zero edge, and is read by its name.
func TestCenterEdge(t *testing.T) {
	p := placement.Popup{AnchorRect: placement.Rect{100, 100, 40, 20}, Size: placement.Size{Width: 10, Height: 10}}
	want := p.Solve()
	p.Anchor, p.Gravity = placement.Center, placement.Center
	if got := p.Solve(); got != want {
		t.Errorf("centred %v, want %v", got, want)
	}
	if e, err := placement.ParseEdge(placement.Center.String()); err != nil || e != placement.Center {
		t.Errorf("parsed %v, %v", e, err)
	}
}
