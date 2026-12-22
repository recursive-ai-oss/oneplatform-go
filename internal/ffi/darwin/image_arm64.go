//go:build darwin && !ios && arm64

package darwin

import "errors"

// ImagePixels draws a CGImage into 8-bit pixels in blue, green, red, alpha
// order, rows top to bottom, in the sRGB color space.
func ImagePixels(image uintptr) (width, height int, pix []byte, err error) {
	if image == 0 {
		return 0, 0, nil, errImage
	}
	width = int(Func("CGImageGetWidth", []uintptr{image}))
	height = int(Func("CGImageGetHeight", []uintptr{image}))
	if width <= 0 || height <= 0 || width > maxImageSide || height > maxImageSide {
		return 0, 0, nil, errImage
	}
	pix = make([]byte, width*height*4)
	space := Func("CGColorSpaceCreateWithName", []uintptr{Constant("kCGColorSpaceSRGB")})
	defer CFRelease(space)
	Buffer(pix, func(p uintptr) {
		ctx := Func("CGBitmapContextCreate", []uintptr{p, uintptr(width), uintptr(height), 8, uintptr(width * 4), space, imageBGRA})
		if ctx == 0 {
			err = errors.New("darwin: cannot create a bitmap context")
			return
		}
		// CGRect is four doubles, passed in the floating-point registers.
		Func("CGContextDrawImage", []uintptr{ctx, image}, 0, 0, float64(width), float64(height))
		CFRelease(ctx)
	})
	return width, height, pix, err
}
