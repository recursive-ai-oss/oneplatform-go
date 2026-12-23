//go:build darwin && !ios && (amd64 || arm64)

package darwin

// Reading media files with AVFoundation (AVAssetReader), which decodes with
// the system's own codecs.

import (
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

// MediaError is a failure AVFoundation reported.
type MediaError struct {
	// Code is the NSError code, 0 if there was none.
	Code int
	// Reason is the error's description.
	Reason string
}

func (e *MediaError) Error() string { return fmt.Sprintf("darwin: %s (%d)", e.Reason, e.Code) }

const (
	// maxSoundBytes bounds one block of decoded sound.
	maxSoundBytes = 64 << 20
	// maxPlaneBytes bounds one plane of a decoded picture.
	maxPlaneBytes = 512 << 20
	// maxTrackSide bounds the sides of a picture.
	maxTrackSide = 16384
)

// cmTime is CMTime (CMTime.h).
type cmTime struct {
	value int64
	scale int32
	flags uint32
	epoch int64
}

const (
	cmTimeValid            = 1
	cmTimePositiveInfinity = 4
)

func cmTimeOf(d time.Duration) cmTime {
	return cmTime{value: int64(d), scale: int32(time.Second), flags: cmTimeValid}
}

// duration is 0 for a time that is not a finite number.
func (t cmTime) duration() time.Duration {
	if t.flags&cmTimeValid == 0 || t.flags&^(cmTimeValid|2) != 0 || t.scale <= 0 {
		return 0
	}
	s := t.value / int64(t.scale)
	if s > int64(math.MaxInt64/time.Second)-1 || s < -int64(math.MaxInt64/time.Second)+1 {
		return 0
	}
	return time.Duration(s)*time.Second + time.Duration(t.value%int64(t.scale))*time.Second/time.Duration(t.scale)
}

var mediaFrameworks = sync.OnceValue(func() error {
	for _, name := range []string{"CoreMedia", "CoreVideo", "AVFoundation"} {
		if err := LoadFramework(name); err != nil {
			return err
		}
	}
	return nil
})

// invokeInto sends a message through NSInvocation, which follows the calling
// convention for structures the message functions of this package do not:
// args point at the arguments and ret receives the result, of size bytes.
func invokeInto(obj ID, sel string, ret unsafe.Pointer, size uintptr, args ...unsafe.Pointer) bool {
	if obj == 0 {
		return false
	}
	sig := Send(obj, "methodSignatureForSelector:", Sel(sel))
	if sig == 0 || ret != nil && Send(sig, "methodReturnLength") != size {
		return false
	}
	inv := Send(Class("NSInvocation"), "invocationWithMethodSignature:", sig)
	if inv == 0 {
		return false
	}
	Send(inv, "setSelector:", Sel(sel))
	Send(inv, "setTarget:", obj)
	var pin runtime.Pinner
	defer pin.Unpin()
	for i, a := range args {
		pin.Pin(a)
		Send(inv, "setArgument:atIndex:", uintptr(a), uintptr(i+2))
	}
	Send(inv, "invoke")
	if ret != nil {
		pin.Pin(ret)
		Send(inv, "getReturnValue:", uintptr(ret))
	}
	return true
}

// MediaTrack is one track of a media file.
type MediaTrack struct {
	id ID
	// FourCC is the codec, as in the track's format description.
	FourCC uint32
	// Width and Height are the coded size of pictures.
	Width, Height int
	// SampleRate and Channels describe sound as it is stored.
	SampleRate float64
	Channels   int
	FrameRate  float64
	// Matrix is the Y'CbCr matrix the stream states, such as
	// "ITU_R_709_2", or empty.
	Matrix    string
	FullRange bool
	Decodable bool
}

// MediaFile is an open AVURLAsset.
type MediaFile struct {
	asset        ID
	Duration     time.Duration
	Audio, Video *MediaTrack
}

// OpenMedia opens a file and reads its first sound and picture tracks.
func OpenMedia(path string) (f *MediaFile, err error) {
	if err := mediaFrameworks(); err != nil {
		return nil, err
	}
	Pool(func() {
		url := Send(Class("NSURL"), "fileURLWithPath:", String(path))
		if url == 0 {
			err = &MediaError{Reason: "not a path"}
			return
		}
		options := dictionary(Constant("AVURLAssetPreferPreciseDurationAndTimingKey"), Send(Class("NSNumber"), "numberWithBool:", 1))
		asset := Send(Class("AVURLAsset"), "URLAssetWithURL:options:", url, options)
		if asset == 0 {
			err = &MediaError{Reason: "no asset"}
			return
		}
		file := &MediaFile{asset: Retain(asset)}
		file.Audio = firstTrack(asset, "soun")
		file.Video = firstTrack(asset, "vide")
		if file.Audio == nil && file.Video == nil {
			err = assetError(asset)
			file.Close()
			return
		}
		var d cmTime
		if invokeInto(asset, "duration", unsafe.Pointer(&d), unsafe.Sizeof(d)) {
			file.Duration = max(d.duration(), 0)
		}
		f = file
	})
	return f, err
}

func assetError(asset ID) error {
	var e uintptr
	var pin runtime.Pinner
	pin.Pin(&e)
	defer pin.Unpin()
	Send(asset, "statusOfValueForKey:error:", String("tracks"), uintptr(unsafe.Pointer(&e)))
	return mediaError(e, "the file has no sound or pictures")
}

// mediaError reads an NSError, or says fallback when there is none.
func mediaError(e ID, fallback string) *MediaError {
	if e == 0 {
		return &MediaError{Reason: fallback}
	}
	reason, _ := GoString(Send(e, "localizedDescription"), 4096)
	if why, _ := GoString(Send(e, "localizedFailureReason"), 4096); why != "" {
		reason += ": " + why
	}
	return &MediaError{Code: int(Send(e, "code")), Reason: reason}
}

func dictionary(pairs ...ID) ID {
	d := Send(Class("NSMutableDictionary"), "dictionary")
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] != 0 && pairs[i+1] != 0 {
			Send(d, "setObject:forKey:", pairs[i+1], pairs[i])
		}
	}
	return d
}

// firstTrack describes the first track of a media type, retaining it.
func firstTrack(asset ID, kind string) *MediaTrack {
	tracks := Send(asset, "tracksWithMediaType:", String(kind))
	if tracks == 0 || Send(tracks, "count") == 0 {
		return nil
	}
	track := Send(tracks, "objectAtIndex:", 0)
	t := &MediaTrack{id: Retain(track), Decodable: Bool(track, "isDecodable")}
	var rate float32
	if invokeInto(track, "nominalFrameRate", unsafe.Pointer(&rate), unsafe.Sizeof(rate)) && rate > 0 {
		t.FrameRate = float64(rate)
	}
	descriptions := Send(track, "formatDescriptions")
	if descriptions == 0 || Send(descriptions, "count") == 0 {
		return t
	}
	d := Send(descriptions, "objectAtIndex:", 0)
	t.FourCC = uint32(Func("CMFormatDescriptionGetMediaSubType", []uintptr{d}))
	if kind == "vide" {
		// CMVideoDimensions is two int32 in one register.
		size := Func("CMVideoFormatDescriptionGetDimensions", []uintptr{d})
		t.Width, t.Height = int(int32(size)), int(int32(uint64(size)>>32))
		if t.Width < 0 || t.Height < 0 || t.Width > maxTrackSide || t.Height > maxTrackSide {
			t.Width, t.Height = 0, 0
		}
		if m := Func("CMFormatDescriptionGetExtension", []uintptr{d, String("CVImageBufferYCbCrMatrix")}); m != 0 {
			t.Matrix, _ = GoString(m, 64)
		}
		if full := Func("CMFormatDescriptionGetExtension", []uintptr{d, String("FullRangeVideo")}); full != 0 {
			t.FullRange = Bool(full, "boolValue")
		}
		return t
	}
	if a, ok := basicDescription(d); ok {
		if a.rate > 0 && a.rate < 1e7 {
			t.SampleRate = a.rate
		}
		t.Channels = int(min(a.channels, 1024))
	}
	return t
}

// streamDescription holds the fields of AudioStreamBasicDescription
// (CoreAudioBaseTypes.h) read here.
type streamDescription struct {
	rate           float64
	format, flags  uint32
	channels, bits uint32
}

func basicDescription(format ID) (a streamDescription, ok bool) {
	p := Func("CMAudioFormatDescriptionGetStreamBasicDescription", []uintptr{format})
	if p == 0 {
		return a, false
	}
	// A double and eight 32-bit words.
	w := unsafe.Slice((*uint32)(foreign(p)), 10)
	return streamDescription{rate: math.Float64frombits(uint64(w[0]) | uint64(w[1])<<32), format: w[2], flags: w[3],
		channels: w[7], bits: w[8]}, true
}

// Close releases the asset.
func (f *MediaFile) Close() {
	Pool(func() {
		for _, t := range []*MediaTrack{f.Audio, f.Video} {
			if t != nil {
				Release(t.id)
				t.id = 0
			}
		}
		Release(f.asset)
		f.asset = 0
	})
}

// MediaOutput decodes one track. It is for one goroutine at a time.
type MediaOutput struct {
	asset, track ID
	settings     []ID // pairs of key and value, retained
	// reader is 0 before the first Start and after Close.
	reader, output ID
	// sample and pixels are what the last picture's planes live in.
	sample, pixels uintptr
	sound          []float32
}

const (
	fourLPCM = 0x6c70636d // 'lpcm'
	// kCVPixelFormatType of 4:2:0 pictures in two planes (CVPixelBuffer.h).
	pixel420v  = 0x34323076 // '420v': 8-bit, video range
	pixel420f  = 0x34323066 // '420f': 8-bit, full range
	pixel420x  = 0x78343230 // 'x420': 10-bit, video range
	pixel420xf = 0x78663230 // 'xf20': 10-bit, full range
)

func (f *MediaFile) output(t *MediaTrack, settings func() []ID) (o *MediaOutput, err error) {
	if t == nil || t.id == 0 {
		return nil, errors.New("darwin: no such track")
	}
	Pool(func() {
		o = &MediaOutput{asset: Retain(f.asset), track: Retain(t.id)}
		for _, v := range settings() {
			o.settings = append(o.settings, Retain(v))
		}
		err = o.start(0)
	})
	if err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func number(v uint32) ID { return Send(Class("NSNumber"), "numberWithUnsignedInt:", uintptr(v)) }

// AudioOutput decodes a sound track to interleaved float samples.
func (f *MediaFile) AudioOutput() (*MediaOutput, error) {
	return f.output(f.Audio, func() []ID {
		no := Send(Class("NSNumber"), "numberWithBool:", 0)
		return []ID{
			Constant("AVFormatIDKey"), number(fourLPCM),
			Constant("AVLinearPCMBitDepthKey"), number(32),
			Constant("AVLinearPCMIsFloatKey"), Send(Class("NSNumber"), "numberWithBool:", 1),
			Constant("AVLinearPCMIsBigEndianKey"), no,
			Constant("AVLinearPCMIsNonInterleaved"), no,
		}
	})
}

// VideoOutput decodes a picture track to 4:2:0 in two planes, of 16-bit words
// when deep.
func (f *MediaFile) VideoOutput(deep bool) (*MediaOutput, error) {
	return f.output(f.Video, func() []ID {
		format := uint32(pixel420v)
		switch {
		case deep && f.Video.FullRange:
			format = pixel420xf
		case deep:
			format = pixel420x
		case f.Video.FullRange:
			format = pixel420f
		}
		return []ID{Constant("kCVPixelBufferPixelFormatTypeKey"), number(format)}
	})
}

// Start makes the output decode from t on. An AVAssetReader reads forwards
// only, so a new one is made.
func (o *MediaOutput) Start(t time.Duration) (err error) {
	Pool(func() { err = o.start(t) })
	return err
}

func (o *MediaOutput) start(t time.Duration) error {
	o.stop()
	var e uintptr
	var pin runtime.Pinner
	pin.Pin(&e)
	defer pin.Unpin()
	reader := Send(Class("AVAssetReader"), "assetReaderWithAsset:error:", o.asset, uintptr(unsafe.Pointer(&e)))
	if reader == 0 {
		return mediaError(e, "no asset reader")
	}
	output := Send(Class("AVAssetReaderTrackOutput"), "assetReaderTrackOutputWithTrack:outputSettings:", o.track, dictionary(o.settings...))
	if output == 0 || !Bool(reader, "canAddOutput:", output) {
		return &MediaError{Code: -11833, Reason: "the track cannot be decoded"}
	}
	Send(output, "setAlwaysCopiesSampleData:", 0)
	Send(reader, "addOutput:", output)
	if t > 0 {
		// CMTimeRange is a start and a duration.
		span := [2]cmTime{cmTimeOf(t), {scale: 1, flags: cmTimeValid | cmTimePositiveInfinity}}
		if !invokeInto(reader, "setTimeRange:", nil, 0, unsafe.Pointer(&span)) {
			return &MediaError{Reason: "cannot seek"}
		}
	}
	if !Bool(reader, "startReading") {
		return mediaError(Send(reader, "error"), "cannot start reading")
	}
	o.reader, o.output = Retain(reader), Retain(output)
	return nil
}

// drop releases the last sample.
func (o *MediaOutput) drop() {
	if o.pixels != 0 {
		Func("CVPixelBufferUnlockBaseAddress", []uintptr{o.pixels, 1})
		o.pixels = 0
	}
	CFRelease(o.sample)
	o.sample = 0
}

func (o *MediaOutput) stop() {
	o.drop()
	if o.reader != 0 {
		if Send(o.reader, "status") == 1 { // AVAssetReaderStatusReading
			Send(o.reader, "cancelReading")
		}
		Release(o.output)
		Release(o.reader)
		o.reader, o.output = 0, 0
	}
}

// Close releases the output.
func (o *MediaOutput) Close() {
	Pool(func() {
		o.stop()
		for _, v := range o.settings {
			Release(v)
		}
		Release(o.track)
		Release(o.asset)
		o.settings, o.track, o.asset = nil, 0, 0
	})
}

// next returns the next sample buffer that holds samples, and its time and
// the duration of one sample; io.EOF at the end.
func (o *MediaOutput) next() (at, duration time.Duration, err error) {
	o.drop()
	if o.reader == 0 {
		return 0, 0, &MediaError{Reason: "the reader did not start"}
	}
	for empty := 0; empty < 1024; empty++ {
		o.sample = 0
		// copyNextSampleBuffer may only be called while the reader reads.
		if Send(o.reader, "status") == 1 {
			o.sample = Send(o.output, "copyNextSampleBuffer")
		}
		if o.sample == 0 {
			if Send(o.reader, "status") == 2 { // AVAssetReaderStatusCompleted
				return 0, 0, io.EOF
			}
			return 0, 0, mediaError(Send(o.reader, "error"), "reading stopped")
		}
		if Func("CMSampleBufferGetNumSamples", []uintptr{o.sample}) == 0 {
			o.drop()
			continue
		}
		// CMSampleTimingInfo: duration, presentation and decode times.
		var timing [3]cmTime
		var pin runtime.Pinner
		pin.Pin(&timing)
		status := Func("CMSampleBufferGetSampleTimingInfo", []uintptr{o.sample, 0, uintptr(unsafe.Pointer(&timing))})
		pin.Unpin()
		if int32(status) != 0 {
			return 0, 0, &MediaError{Code: int(int32(status)), Reason: "a sample without a time"}
		}
		return timing[1].duration(), timing[0].duration(), nil
	}
	return 0, 0, &MediaError{Reason: "only empty samples"}
}

// NextSound returns the next block of an audio output, good until the next
// call, with its time and format.
func (o *MediaOutput) NextSound() (samples []float32, at time.Duration, rate float64, channels int, err error) {
	Pool(func() {
		if at, _, err = o.next(); err != nil {
			return
		}
		a, ok := basicDescription(Func("CMSampleBufferGetFormatDescription", []uintptr{o.sample}))
		if !ok || a.format != fourLPCM || a.bits != 32 || a.flags&1 == 0 {
			err = &MediaError{Reason: "the sound is not in the format asked for"}
			return
		}
		rate, channels = a.rate, int(min(a.channels, 1024))
		block := Func("CMSampleBufferGetDataBuffer", []uintptr{o.sample})
		var n uintptr
		if block != 0 {
			n = Func("CMBlockBufferGetDataLength", []uintptr{block})
		}
		if n < 4 || n > maxSoundBytes {
			err = &MediaError{Reason: "a block of sound of no sensible size"}
			return
		}
		if cap(o.sound) < int(n/4) {
			o.sound = make([]float32, n/4)
		}
		samples = o.sound[:n/4]
		var pin runtime.Pinner
		pin.Pin(&samples[0])
		defer pin.Unpin()
		if status := Func("CMBlockBufferCopyDataBytes", []uintptr{block, 0, n / 4 * 4, uintptr(unsafe.Pointer(&samples[0]))}); int32(status) != 0 {
			err = &MediaError{Code: int(int32(status)), Reason: "cannot copy the sound"}
			samples = nil
		}
	})
	return samples, at, rate, channels, err
}

// MediaPicture is a locked picture: a plane of luma and one of interleaved Cb
// and Cr, good until the next call on the output.
type MediaPicture struct {
	Y, UV             []byte
	YStride, UVStride int
	Width, Height     int
}

// NextPicture returns when the next picture of a video output shows and for
// how long (0 if unknown). Picture gives its pixels.
func (o *MediaOutput) NextPicture() (at, duration time.Duration, err error) {
	Pool(func() { at, duration, err = o.next() })
	return at, duration, err
}

// Picture maps the pixels of the last NextPicture.
func (o *MediaOutput) Picture() (p MediaPicture, err error) {
	Pool(func() {
		if o.sample == 0 {
			err = &MediaError{Reason: "no picture"}
			return
		}
		if o.pixels == 0 {
			buffer := Func("CMSampleBufferGetImageBuffer", []uintptr{o.sample})
			if buffer == 0 || Func("CVPixelBufferGetPlaneCount", []uintptr{buffer}) != 2 ||
				int32(Func("CVPixelBufferLockBaseAddress", []uintptr{buffer, 1})) != 0 {
				err = &MediaError{Reason: "a sample without a readable picture"}
				return
			}
			o.pixels = buffer
		}
		plane := func(i uintptr) (b []byte, stride, height int) {
			address := Func("CVPixelBufferGetBaseAddressOfPlane", []uintptr{o.pixels, i})
			stride = int(Func("CVPixelBufferGetBytesPerRowOfPlane", []uintptr{o.pixels, i}))
			height = int(Func("CVPixelBufferGetHeightOfPlane", []uintptr{o.pixels, i}))
			if address == 0 || stride <= 0 || height <= 0 || stride > 8*maxTrackSide || height > maxTrackSide || stride*height > maxPlaneBytes {
				return nil, 0, 0
			}
			return unsafe.Slice((*byte)(foreign(address)), stride*height), stride, height
		}
		p.Y, p.YStride, _ = plane(0)
		p.UV, p.UVStride, _ = plane(1)
		p.Width = int(Func("CVPixelBufferGetWidth", []uintptr{o.pixels}))
		p.Height = int(Func("CVPixelBufferGetHeight", []uintptr{o.pixels}))
		if p.Y == nil || p.UV == nil {
			err = &MediaError{Reason: "a picture of no sensible size"}
		}
	})
	return p, err
}

// HardwareDecodes reports whether VideoToolbox has a hardware decoder for a
// CoreMedia codec type.
func HardwareDecodes(codec uint32) bool {
	if LoadFramework("VideoToolbox") != nil {
		return false
	}
	return Func("VTIsHardwareDecodeSupported", []uintptr{uintptr(codec)})&0xff != 0
}
