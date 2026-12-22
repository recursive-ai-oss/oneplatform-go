//go:build darwin && !ios && arm64

package darwin

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"
)

func validUTF8(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }

// Func calls a C function of a loaded framework with integer and
// floating-point arguments and returns the integer result; 0 if the function
// does not exist.
func Func(name string, args []uintptr, floats ...float64) uintptr {
	fn := symbol(name)
	if fn == 0 {
		return 0
	}
	return invoke(fn, args, floats).r0
}

// CFRelease releases a Core Foundation object; 0 is ignored.
func CFRelease(obj uintptr) {
	if obj != 0 {
		Func("CFRelease", []uintptr{obj})
	}
}

const (
	// maxImageSide bounds the sides of an image in pixels.
	maxImageSide = 16384
	// CGImageAlphaNoneSkipFirst | kCGBitmapByteOrder32Little (CGImage.h):
	// bytes B, G, R and an unused one.
	imageBGRX = 6 | 2<<12
	// CGImageAlphaPremultipliedFirst with the same byte order.
	imageBGRA = 2 | 2<<12
)

// errImage reports a pixel buffer that does not describe an image.
var errImage = errors.New("darwin: invalid image")

// NewImage returns a CGImage (release it with CFRelease) holding a copy of an
// image of 4 bytes per pixel in blue, green, red, alpha order with stride
// bytes per row, in the sRGB color space. With alpha false the fourth byte is
// ignored and the image is opaque; otherwise the colors are premultiplied.
func NewImage(pixels []byte, width, height, stride int, alpha bool) (uintptr, error) {
	if width <= 0 || height <= 0 || width > maxImageSide || height > maxImageSide ||
		stride < width*4 || stride > maxImageSide*8 || len(pixels) < stride*(height-1)+width*4 {
		return 0, errImage
	}
	n := stride*(height-1) + width*4
	var p runtime.Pinner
	p.Pin(&pixels[0])
	data := Func("CFDataCreate", []uintptr{0, uintptr(unsafe.Pointer(&pixels[0])), uintptr(n)})
	p.Unpin()
	if data == 0 {
		return 0, errImage
	}
	defer CFRelease(data)
	provider := Func("CGDataProviderCreateWithCFData", []uintptr{data})
	space := Func("CGColorSpaceCreateWithName", []uintptr{Constant("kCGColorSpaceSRGB")})
	defer func() {
		Func("CGDataProviderRelease", []uintptr{provider})
		Func("CGColorSpaceRelease", []uintptr{space})
	}()
	if provider == 0 || space == 0 {
		return 0, errImage
	}
	info := uintptr(imageBGRX)
	if alpha {
		info = imageBGRA
	}
	// CGImageCreate takes eleven arguments: the last three are on the stack,
	// packed by size in Apple's convention (decode at 0, the bool
	// shouldInterpolate at 8, the int32 rendering intent at 12).
	img := Func("CGImageCreate", []uintptr{uintptr(width), uintptr(height), 8, 32, uintptr(stride), space, info, provider,
		0, 0})
	if img == 0 {
		return 0, errImage
	}
	return img, nil
}

// cString returns a pinned copy of s ending in NUL.
func cString(s string, p *runtime.Pinner) uintptr {
	b := append([]byte(s), 0)
	p.Pin(&b[0])
	return uintptr(unsafe.Pointer(&b[0]))
}

// maxEnv bounds the value read by Getenv.
const maxEnv = 1 << 20

// Setenv sets a variable in the C environment, which the system frameworks
// read; os.Setenv does not reach it in a program built without cgo.
func Setenv(name, value string) error {
	if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(value, 0) {
		return errors.New("darwin: invalid environment variable")
	}
	var p runtime.Pinner
	defer p.Unpin()
	fn := symbol("setenv")
	if fn == 0 || uint32(plain(fn, []uintptr{cString(name, &p), cString(value, &p), 1})) != 0 {
		return errors.New("darwin: setenv failed")
	}
	return nil
}

// Getenv reads a variable of the C environment.
func Getenv(name string) (string, bool) {
	if strings.ContainsRune(name, 0) {
		return "", false
	}
	var p runtime.Pinner
	defer p.Unpin()
	v, strn := symbol("getenv"), symbol("strnlen")
	if v == 0 || strn == 0 {
		return "", false
	}
	r := plain(v, []uintptr{cString(name, &p)})
	if r == 0 {
		return "", false
	}
	n := plain(strn, []uintptr{r, maxEnv})
	return string(copyMemory(r, int(n))), true
}
