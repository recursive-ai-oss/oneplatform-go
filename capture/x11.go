package capture

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"recursiveai.org/go/oneplatform/internal/x11"
	"recursiveai.org/go/oneplatform/placement"
)

// maxStrip bounds the pixels one GetImage asks for, so a reply stays small
// however large the screen is.
const maxStrip = 4 << 20

// maxPixels bounds a capture: 2^28 pixels (a 16384 by 16384 screen).
const maxPixels = 1 << 28

func dialX(ctx context.Context, cfg config) (*x11.Conn, error) {
	c, err := x11.Dial(ctx, cfg.display)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", &UnavailableError{Service: serviceName, Requirement: "a reachable X server: set DISPLAY or use WithDisplayName"}, err)
	}
	return c, nil
}

func x11Displays(ctx context.Context, cfg config) ([]Display, error) {
	c, err := dialX(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return listX(ctx, c)
}

func listX(ctx context.Context, c *x11.Conn) ([]Display, error) {
	scr := c.Screen(0)
	whole := []Display{{ID: 0, Name: "Display 1", Bounds: placement.Rect{Width: int(scr.WidthPixels), Height: int(scr.HeightPixels)}, Scale: 1, Primary: true}}
	rr, err := x11.InitRandR(ctx, c)
	if err != nil {
		if errors.Is(err, x11.ErrNoExtension) {
			return whole, nil
		}
		return nil, err
	}
	mons, err := rr.GetMonitors(ctx, scr.Root, true)
	if err != nil || len(mons) == 0 {
		// RandR older than 1.5, or nothing switched on: the screen is the display.
		return whole, nil
	}
	var out []Display
	for _, m := range mons {
		name, _ := c.GetAtomName(ctx, m.Name)
		out = append(out, Display{Name: name, Primary: m.Primary,
			Bounds: placement.Rect{X: int(m.X), Y: int(m.Y), Width: int(m.Width), Height: int(m.Height)}, Scale: 1})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Primary && !out[j].Primary })
	out[0].Primary = true
	for i := range out {
		out[i].ID = i
		if out[i].Name == "" {
			out[i].Name = "Display " + strconv.Itoa(i+1)
		}
	}
	return out, nil
}

func x11Capture(ctx context.Context, id int, cfg config) (*Image, error) {
	c, err := dialX(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	ds, err := listX(ctx, c)
	if err != nil {
		return nil, err
	}
	if id < 0 || id >= len(ds) {
		return nil, fmt.Errorf("%w: %d (there are %d)", ErrNoSuchDisplay, id, len(ds))
	}
	r := ds[id].Bounds
	w, h := r.Width, r.Height
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 || w*h > maxPixels {
		return nil, fmt.Errorf("capture: display %d has an unusable size %dx%d", id, w, h)
	}
	set := c.Setup()
	scr := c.Screen(0)
	vis, depth, ok := scr.Visual(scr.RootVisual)
	if !ok {
		return nil, errors.New("capture: the root window's visual is not listed")
	}
	pf, ok := set.Format(depth)
	if !ok {
		return nil, fmt.Errorf("capture: no pixmap format for depth %d", depth)
	}
	conv, err := newConverter(vis, pf.BitsPerPixel, set.ImageByteOrder == 1)
	if err != nil {
		return nil, err
	}
	img := &Image{Width: w, Height: h, Pix: make([]byte, w*h*4)}
	rows := maxStrip / (w * 4)
	if rows < 1 {
		rows = 1
	}
	for y := 0; y < h; y += rows {
		n := min(rows, h-y)
		im, err := c.GetImage(ctx, x11.ImageZPixmap, scr.Root.Drawable(), int16(r.X), int16(r.Y+y), uint16(w), uint16(n), 0xffffffff)
		if err != nil {
			return nil, err
		}
		bpp := int(pf.BitsPerPixel) / 8
		// Rows are padded to the format's scanline unit.
		stride := (w*int(pf.BitsPerPixel) + int(pf.ScanlinePad) - 1) / int(pf.ScanlinePad) * int(pf.ScanlinePad) / 8
		if len(im.Data) < stride*n || stride < w*bpp {
			return nil, errors.New("capture: the server's image is shorter than its size says")
		}
		for row := 0; row < n; row++ {
			conv.row(img.Pix[(y+row)*w*4:(y+row+1)*w*4], im.Data[row*stride:row*stride+w*bpp])
		}
	}
	return img, nil
}

// converter turns one row of server pixels into BGRA bytes.
type converter struct {
	bytes      int
	bigEndian  bool
	rs, gs, bs uint
	rw, gw, bw uint
}

func newConverter(v x11.Visual, bpp uint8, big bool) (*converter, error) {
	if bpp != 32 && bpp != 24 && bpp != 16 {
		return nil, fmt.Errorf("capture: %d bits per pixel is not supported", bpp)
	}
	if v.Class != 4 && v.Class != 5 || v.RedMask == 0 || v.GreenMask == 0 || v.BlueMask == 0 {
		return nil, errors.New("capture: the root visual is not true colour")
	}
	c := &converter{bytes: int(bpp) / 8, bigEndian: big}
	c.rs, c.rw = maskShift(v.RedMask)
	c.gs, c.gw = maskShift(v.GreenMask)
	c.bs, c.bw = maskShift(v.BlueMask)
	return c, nil
}

func maskShift(m uint32) (shift, width uint) {
	for m&1 == 0 {
		m >>= 1
		shift++
	}
	for m&1 == 1 {
		m >>= 1
		width++
	}
	return
}

// scale8 widens a width-bit channel to eight bits.
func scale8(v uint32, width uint) byte {
	if width >= 8 {
		return byte(v >> (width - 8))
	}
	return byte(v * 255 / (1<<width - 1))
}

func (c *converter) row(dst, src []byte) {
	for i, o := 0, 0; o+3 < len(dst) && i+c.bytes <= len(src); i, o = i+c.bytes, o+4 {
		var p uint32
		if c.bigEndian {
			for k := 0; k < c.bytes; k++ {
				p = p<<8 | uint32(src[i+k])
			}
		} else {
			for k := c.bytes - 1; k >= 0; k-- {
				p = p<<8 | uint32(src[i+k])
			}
		}
		dst[o] = scale8(p>>c.bs&(1<<c.bw-1), c.bw)
		dst[o+1] = scale8(p>>c.gs&(1<<c.gw-1), c.gw)
		dst[o+2] = scale8(p>>c.rs&(1<<c.rw-1), c.rw)
		dst[o+3] = 255
	}
}
