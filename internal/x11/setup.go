package x11

import (
	"encoding/binary"
)

// Setup is the server's description of itself, received when connecting.
type Setup struct {
	ProtocolMajor, ProtocolMinor uint16
	ReleaseNumber                uint32
	// ResourceIDBase and ResourceIDMask define the ids this client may allocate.
	ResourceIDBase, ResourceIDMask uint32
	MotionBufferSize               uint32
	Vendor                         string
	// MaxRequestLength is the longest request in 4-byte units, before BIG-REQUESTS.
	MaxRequestLength                      uint16
	ImageByteOrder                        uint8 // 0 least significant byte first, 1 most
	BitmapBitOrder                        uint8
	BitmapScanlineUnit, BitmapScanlinePad uint8
	MinKeycode, MaxKeycode                KeyCode
	Formats                               []PixmapFormat
	Screens                               []Screen
}

// PixmapFormat describes how pixels of a depth are stored in a ZPixmap image.
type PixmapFormat struct {
	Depth, BitsPerPixel, ScanlinePad uint8
}

// Screen describes one root window and what it supports.
type Screen struct {
	Root, DefaultColormap              Window
	WhitePixel, BlackPixel             uint32
	CurrentInputMasks                  uint32
	WidthPixels, HeightPixels          uint16
	WidthMM, HeightMM                  uint16
	MinInstalledMaps, MaxInstalledMaps uint16
	RootVisual                         VisualID
	BackingStores                      uint8
	SaveUnders                         bool
	RootDepth                          uint8
	Depths                             []Depth
}

// Depth lists the visuals available at a depth.
type Depth struct {
	Depth   uint8
	Visuals []Visual
}

// Visual describes a pixel format of windows.
type Visual struct {
	ID                           VisualID
	Class                        uint8 // 4 TrueColor, 5 DirectColor
	BitsPerRGB                   uint8
	ColormapEntries              uint16
	RedMask, GreenMask, BlueMask uint32
}

// Visual returns the visual with the given id and its depth.
func (s *Screen) Visual(id VisualID) (Visual, uint8, bool) {
	for _, d := range s.Depths {
		for _, v := range d.Visuals {
			if v.ID == id {
				return v, d.Depth, true
			}
		}
	}
	return Visual{}, 0, false
}

// Format returns the pixmap format for a depth.
func (s *Setup) Format(depth uint8) (PixmapFormat, bool) {
	for _, f := range s.Formats {
		if f.Depth == depth {
			return f, true
		}
	}
	return PixmapFormat{}, false
}

// encodeSetupRequest builds the connection setup request (protocol 11.0,
// little-endian) carrying the authorization.
func encodeSetupRequest(name string, data []byte) []byte {
	b := []byte{'l', 0}
	b = binary.LittleEndian.AppendUint16(b, 11)
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(data)))
	b = append(b, 0, 0)
	b = append(b, name...)
	b = append(b, make([]byte, pad4(len(name))-len(name))...)
	b = append(b, data...)
	b = append(b, make([]byte, pad4(len(data))-len(data))...)
	return b
}

// parseSetup decodes the server's answer: the 8-byte prefix and the
// additional data, concatenated in p. All counts are checked against p.
func parseSetup(p []byte, o byteOrder) (*Setup, error) {
	r := &reader{b: p, o: o}
	switch r.u8(0) {
	case 0:
		n := int(r.u8(1))
		return nil, &ConnectError{Reason: string(r.slice(8, n))}
	case 2:
		return nil, &ConnectError{Authenticate: true, Reason: string(r.slice(8, min(len(p)-8, 4*int(r.u16(6)))))}
	case 1:
	default:
		return nil, &ProtocolError{What: "unknown connection setup status"}
	}
	s := &Setup{
		ProtocolMajor: r.u16(2), ProtocolMinor: r.u16(4),
		ReleaseNumber:  r.u32(8),
		ResourceIDBase: r.u32(12), ResourceIDMask: r.u32(16),
		MotionBufferSize: r.u32(20),
		MaxRequestLength: r.u16(26),
		ImageByteOrder:   r.u8(30), BitmapBitOrder: r.u8(31),
		BitmapScanlineUnit: r.u8(32), BitmapScanlinePad: r.u8(33),
		MinKeycode: KeyCode(r.u8(34)), MaxKeycode: KeyCode(r.u8(35)),
	}
	vlen := int(r.u16(24))
	nroots, nfmt := int(r.u8(28)), int(r.u8(29))
	s.Vendor = string(r.slice(40, vlen))
	off := 40 + pad4(vlen)
	for range nfmt {
		s.Formats = append(s.Formats, PixmapFormat{r.u8(off), r.u8(off + 1), r.u8(off + 2)})
		off += 8
		if r.bad {
			return nil, r.err("setup formats")
		}
	}
	for range nroots {
		sc := Screen{
			Root: Window(r.u32(off)), DefaultColormap: Window(r.u32(off + 4)),
			WhitePixel: r.u32(off + 8), BlackPixel: r.u32(off + 12),
			CurrentInputMasks: r.u32(off + 16),
			WidthPixels:       r.u16(off + 20), HeightPixels: r.u16(off + 22),
			WidthMM: r.u16(off + 24), HeightMM: r.u16(off + 26),
			MinInstalledMaps: r.u16(off + 28), MaxInstalledMaps: r.u16(off + 30),
			RootVisual:    VisualID(r.u32(off + 32)),
			BackingStores: r.u8(off + 36), SaveUnders: r.u8(off+37) != 0,
			RootDepth: r.u8(off + 38),
		}
		nd := int(r.u8(off + 39))
		off += 40
		for range nd {
			d := Depth{Depth: r.u8(off)}
			nv := int(r.u16(off + 2))
			off += 8
			if r.bad || nv*24 > len(p)-off {
				return nil, &ProtocolError{What: "setup: visual count exceeds the message"}
			}
			for range nv {
				d.Visuals = append(d.Visuals, Visual{
					ID: VisualID(r.u32(off)), Class: r.u8(off + 4), BitsPerRGB: r.u8(off + 5),
					ColormapEntries: r.u16(off + 6),
					RedMask:         r.u32(off + 8), GreenMask: r.u32(off + 12), BlueMask: r.u32(off + 16),
				})
				off += 24
			}
			sc.Depths = append(sc.Depths, d)
		}
		if r.bad {
			return nil, r.err("setup screens")
		}
		s.Screens = append(s.Screens, sc)
	}
	if r.bad {
		return nil, r.err("setup")
	}
	return s, nil
}
