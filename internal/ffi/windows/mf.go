//go:build windows

package windows

// Media Foundation's source reader, which demultiplexes a file and decodes its
// streams with the system's codecs
// (https://learn.microsoft.com/windows/win32/medfound/source-reader).

import (
	"encoding/binary"
	"math"
	"sync"
	"unsafe"
)

var (
	mfplat      = systemLibrary("mfplat.dll")
	mfreadwrite = systemLibrary("mfreadwrite.dll")

	pCoIncrementMTAUsage  = lazy(ole32, "CoIncrementMTAUsage")
	pMFFreeMemory         = lazy(ole32, "CoTaskMemFree")
	pMFStartup            = lazy(mfplat, "MFStartup")
	pMFCreateAttributes   = lazy(mfplat, "MFCreateAttributes")
	pMFCreateMediaType    = lazy(mfplat, "MFCreateMediaType")
	pMFTEnumEx            = lazy(mfplat, "MFTEnumEx")
	pMFCreateSourceReader = lazy(mfreadwrite, "MFCreateSourceReaderFromURL")
)

// guid is the common shape of the Media Foundation and FourCC format GUIDs:
// XXXXXXXX-0000-0010-8000-00AA00389B71.
func guid(data1 uint32) GUID {
	return GUID{data1, 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}}
}

// Major types, subtypes and attribute keys (mfapi.h, mfidl.h, mfreadwrite.h).
var (
	MFMediaTypeAudio   = guid(0x73647561) // 'auds'
	MFMediaTypeVideo   = guid(0x73646976) // 'vids'
	MFAudioFormatFloat = guid(3)
	MFVideoFormatNV12  = guid(0x3231564e)
	MFVideoFormatP010  = guid(0x30313050)
	MFVideoFormatRGB32 = guid(22)

	MFMTMajorType     = GUID{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	MFMTSubtype       = GUID{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	MFMTAudioChannels = GUID{0x37e48bf5, 0x645e, 0x4c5b, [8]byte{0x89, 0xde, 0xad, 0xa9, 0xe2, 0x9b, 0x69, 0x6a}}
	MFMTAudioRate     = GUID{0x5faeeae7, 0x0290, 0x4c31, [8]byte{0x9e, 0x8a, 0xc5, 0x34, 0xf6, 0x8d, 0x9d, 0xba}}
	MFMTFrameSize     = GUID{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	MFMTFrameRate     = GUID{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	MFMTDefaultStride = GUID{0x644b4e48, 0x1e02, 0x4516, [8]byte{0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6}}
	MFMTYUVMatrix     = GUID{0x3e23d450, 0x2c75, 0x4d25, [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}
	MFMTNominalRange  = GUID{0xc21b8ee5, 0xb956, 0x4071, [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}
	MFMTAperture      = GUID{0xd7388766, 0x18fe, 0x48c6, [8]byte{0xa1, 0x77, 0xee, 0x89, 0x48, 0x67, 0xc8, 0xc4}}

	mfPDDuration         = GUID{0x6c990d33, 0xbb8e, 0x477a, [8]byte{0x85, 0x98, 0x0d, 0x5d, 0x96, 0xfc, 0xd8, 0x8a}}
	mfReaderVideoConvert = GUID{0xfb394f3d, 0xccf1, 0x42ee, [8]byte{0xbb, 0xb3, 0xf9, 0xb8, 0x45, 0xd5, 0x68, 0x1d}}
	mftCategoryVideo     = GUID{0xd6c02d4b, 0x6833, 0x45b4, [8]byte{0x97, 0x1a, 0x05, 0xa4, 0xb0, 0x4b, 0xab, 0x91}}
	mftCategoryAudio     = GUID{0x9ea73fb4, 0xef7a, 0x4559, [8]byte{0x8d, 0x5d, 0x71, 0x9d, 0x8f, 0x04, 0x26, 0xc7}}
	iidIMF2DBuffer       = GUID{0x7dc9d5f9, 0x9ed9, 0x44ec, [8]byte{0x9b, 0xbf, 0x06, 0x00, 0xbb, 0x58, 0x9f, 0xbb}}
)

// Source reader stream indices and flags (mfreadwrite.h).
const (
	MFVideoStream = 0xfffffffc
	MFAudioStream = 0xfffffffd
	mfAllStreams  = 0xfffffffe
	mfMediaSource = 0xffffffff

	MFReaderError       = 0x1
	MFReaderEndOfStream = 0x2
	MFReaderTypeChanged = 0x20
)

var startMedia = sync.OnceValue(func() error {
	// Keeps the multithreaded apartment alive, which threads that never
	// initialized COM then belong to: a goroutine may call from any.
	var cookie uintptr
	if r, _ := pCoIncrementMTAUsage.invoke(ref(&cookie)); HRESULT(int32(r)).Failed() {
		return HRESULT(int32(r))
	}
	if !pMFStartup.Available() {
		return ErrNotFound
	}
	// MF_VERSION, MFSTARTUP_FULL.
	if r, _ := pMFStartup.Call(0x20070, 0); HRESULT(int32(r)).Failed() {
		return HRESULT(int32(r))
	}
	return nil
})

// StartMedia starts Media Foundation once for the process.
func StartMedia() error { return startMedia() }

func result(r uintptr) error {
	if h := HRESULT(int32(r)); h.Failed() {
		return h
	}
	return nil
}

func comCall(obj uintptr, index int, args ...arg) error {
	if h := vtblInvoke(obj, index, args...); h.Failed() {
		return h
	}
	return nil
}

// MFObject is a reference to a COM object of Media Foundation.
type MFObject struct{ p uintptr }

// Release drops the reference; the zero value is ignored.
func (o *MFObject) Release() {
	if o.p != 0 {
		Release(o.p)
		o.p = 0
	}
}

// Valid reports whether there is an object.
func (o MFObject) Valid() bool { return o.p != 0 }

// MFAttributes is an IMFAttributes store: a media type or a sample.
type MFAttributes struct{ MFObject }

// Uint32 reads a UINT32 attribute.
func (a MFAttributes) Uint32(key GUID) (uint32, bool) {
	var v uint32
	err := comCall(a.p, 7, ref(&key), ref(&v))
	return v, err == nil
}

// Uint64 reads a UINT64 attribute.
func (a MFAttributes) Uint64(key GUID) (uint64, bool) {
	v := new(uint64)
	err := comCall(a.p, 8, ref(&key), ref(v))
	return *v, err == nil
}

// GUID reads a GUID attribute.
func (a MFAttributes) GUID(key GUID) (GUID, bool) {
	var v GUID
	err := comCall(a.p, 10, ref(&key), ref(&v))
	return v, err == nil
}

// Blob reads a blob attribute of at most len(b) bytes into b.
func (a MFAttributes) Blob(key GUID, b []byte) (int, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n uint32
	err := comCall(a.p, 15, ref(&key), elems(b), val(uintptr(len(b))), ref(&n))
	return min(int(n), len(b)), err == nil
}

func (a MFAttributes) setUint32(key GUID, v uint32) error {
	return comCall(a.p, 21, ref(&key), val(uintptr(v)))
}

func (a MFAttributes) setGUID(key, v GUID) error {
	return comCall(a.p, 24, ref(&key), ref(&v))
}

// SourceReader is an IMFSourceReader. It is for one goroutine at a time.
type SourceReader struct{ MFObject }

// OpenSourceReader opens a file path or URL. convert lets the reader convert
// pictures to RGB.
func OpenSourceReader(url string, convert bool) (SourceReader, error) {
	var attributes MFAttributes
	if convert {
		r, _ := pMFCreateAttributes.invoke(ref(&attributes.p), val(1))
		if err := result(r); err != nil {
			return SourceReader{}, err
		}
		defer attributes.Release()
		if err := attributes.setUint32(mfReaderVideoConvert, 1); err != nil {
			return SourceReader{}, err
		}
	}
	name := UTF16(url)
	var s SourceReader
	r, _ := pMFCreateSourceReader.invoke(elems(name), val(attributes.p), ref(&s.p))
	return s, result(r)
}

// Select leaves stream as the only one the reader reads.
func (s SourceReader) Select(stream uint32) error {
	if err := comCall(s.p, 4, val(mfAllStreams), val(0)); err != nil {
		return err
	}
	return comCall(s.p, 4, val(uintptr(stream)), val(1))
}

// NativeType is the type of a stream as the file stores it.
func (s SourceReader) NativeType(stream uint32) (MFAttributes, error) {
	var t MFAttributes
	err := comCall(s.p, 5, val(uintptr(stream)), val(0), ref(&t.p))
	return t, err
}

// CurrentType is the type the reader hands a stream out as.
func (s SourceReader) CurrentType(stream uint32) (MFAttributes, error) {
	var t MFAttributes
	err := comCall(s.p, 6, val(uintptr(stream)), ref(&t.p))
	return t, err
}

// SetType asks for a stream in a major type and subtype; the reader loads the
// decoder that gives it.
func (s SourceReader) SetType(stream uint32, major, sub GUID) error {
	var t MFAttributes
	r, _ := pMFCreateMediaType.invoke(ref(&t.p))
	if err := result(r); err != nil {
		return err
	}
	defer t.Release()
	if err := t.setGUID(MFMTMajorType, major); err != nil {
		return err
	}
	if err := t.setGUID(MFMTSubtype, sub); err != nil {
		return err
	}
	return comCall(s.p, 7, val(uintptr(stream)), val(0), val(t.p))
}

// propVariant is PROPVARIANT holding a 64-bit integer (propidlbase.h).
type propVariant struct {
	vt    uint16
	_     [3]uint16
	value int64
	_     uintptr
}

const vtI8 = 20

// Duration is the file's length in units of 100 ns, 0 if unknown.
func (s SourceReader) Duration() int64 {
	key := mfPDDuration
	var v propVariant
	if comCall(s.p, 12, val(mfMediaSource), ref(&key), ref(&v)) != nil || v.vt != 21 {
		return 0 // VT_UI8
	}
	return max(v.value, 0)
}

// SeekTo moves to a time in units of 100 ns; the streams go on from the key
// frame at or before it.
func (s SourceReader) SeekTo(at int64) error {
	var format GUID // GUID_NULL: 100 ns units
	v := propVariant{vt: vtI8, value: at}
	return comCall(s.p, 8, ref(&format), ref(&v))
}

// MFSample is an IMFSample.
type MFSample struct{ MFObject }

// Read reads the next sample of a stream, which may be none. time is in units
// of 100 ns.
func (s SourceReader) Read(stream uint32) (sample MFSample, flags uint32, time int64, err error) {
	var actual uint32
	at := new(int64)
	err = comCall(s.p, 9, val(uintptr(stream)), val(0), ref(&actual), ref(&flags), ref(at), ref(&sample.p))
	return sample, flags, *at, err
}

// Duration is how long the sample lasts, in units of 100 ns, 0 if unknown.
func (s MFSample) Duration() int64 {
	v := new(int64)
	if comCall(s.p, 37, ref(v)) != nil {
		return 0
	}
	return *v
}

// MFBuffer is the locked memory of a sample.
type MFBuffer struct {
	buffer, plane uintptr
	// Data is good until Unlock.
	Data []byte
	// Pitch is the bytes from one row of a picture to the next, 0 when the
	// buffer does not say.
	Pitch int
}

// maxBuffer bounds a sample's memory.
const maxBuffer = maxOSBlock

// Lock maps the sample's bytes. For a picture of rows rows (all planes
// counted) the buffer's own two-dimensional layout is used when it has one.
func (s MFSample) Lock(rows int) (b MFBuffer, err error) {
	// ConvertToContiguousBuffer.
	if err = comCall(s.p, 41, ref(&b.buffer)); err != nil {
		return b, err
	}
	if rows > 0 && rows <= 1<<20 {
		key := iidIMF2DBuffer
		if comCall(b.buffer, 0, ref(&key), ref(&b.plane)) == nil {
			var scan uintptr
			var pitch int32
			if comCall(b.plane, 3, ref(&scan), ref(&pitch)) == nil {
				if pitch > 0 && int(pitch) <= math.MaxInt32/rows && int(pitch)*rows <= maxBuffer {
					b.Data, b.Pitch = OSBytes(scan, int(pitch)*rows), int(pitch)
					return b, nil
				}
				VtblCall(b.plane, 4) // Unlock2D
			}
			Release(b.plane)
			b.plane = 0
		}
	}
	var data uintptr
	var most, length uint32
	if err = comCall(b.buffer, 3, ref(&data), ref(&most), ref(&length)); err != nil {
		Release(b.buffer)
		return MFBuffer{}, err
	}
	b.Data = OSBytes(data, int(length))
	return b, nil
}

// Unlock releases the memory.
func (b *MFBuffer) Unlock() {
	if b.buffer == 0 {
		return
	}
	if b.plane != 0 {
		VtblCall(b.plane, 4) // Unlock2D
		Release(b.plane)
	} else {
		VtblCall(b.buffer, 4) // Unlock
	}
	Release(b.buffer)
	*b = MFBuffer{}
}

// registerType is MFT_REGISTER_TYPE_INFO.
type registerType struct{ major, sub GUID }

// HasDecoder reports whether a decoder of the subtype, a FourCC or WAVE format
// tag, is registered for audio or video.
func HasDecoder(video bool, format uint32) bool {
	if StartMedia() != nil || !pMFTEnumEx.Available() {
		return false
	}
	category, input := mftCategoryAudio, registerType{MFMediaTypeAudio, guid(format)}
	if video {
		category, input.major = mftCategoryVideo, MFMediaTypeVideo
	}
	// MFT_ENUM_FLAG_SYNCMFT, _ASYNCMFT, _HARDWARE and _SORTANDFILTER.
	const flags = 0x47
	var list uintptr
	var count uint32
	in, out, n := ref(&input), ref(&list), ref(&count)
	var r uintptr
	if isARM64 {
		// The category is passed by value: two registers on arm64, a
		// reference on amd64.
		lo := uint64(category.Data1) | uint64(category.Data2)<<32 | uint64(category.Data3)<<48
		hi := binary.LittleEndian.Uint64(category.Data4[:])
		r, _ = pMFTEnumEx.invoke(val(uintptr(lo)), val(uintptr(hi)), val(flags), in, val(0), out, n)
	} else {
		r, _ = pMFTEnumEx.invoke(ref(&category), val(flags), in, val(0), out, n)
	}
	if result(r) != nil || list == 0 {
		return false
	}
	for i := range min(int(count), 1024) {
		Release(Load[uintptr](list + uintptr(i)*unsafe.Sizeof(list)))
	}
	pMFFreeMemory.Call(list)
	return count > 0
}
