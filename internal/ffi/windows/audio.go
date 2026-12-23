//go:build windows

package windows

// Sound output through WASAPI in shared mode
// (https://learn.microsoft.com/windows/win32/coreaudio/wasapi), where the
// system mixes the streams of all programs.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"unsafe"
)

// Class and interface identifiers (mmdeviceapi.h, audioclient.h,
// audiopolicy.h).
var (
	clsidMMDeviceEnumerator = GUID{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidMMDeviceEnumerator   = GUID{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidAudioClient          = GUID{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidAudioRenderClient    = GUID{0xf294acfc, 0x3146, 0x4483, [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
	iidAudioClock           = GUID{0xcd63314f, 0x3fba, 0x4a1b, [8]byte{0x81, 0x2c, 0xef, 0x96, 0x35, 0x87, 0x28, 0xe7}}
	iidAudioStreamVolume    = GUID{0x93014887, 0x242d, 0x4068, [8]byte{0x8a, 0x15, 0xcf, 0x5e, 0x93, 0xb9, 0x0f, 0xe3}}
	iidAudioSessionControl  = GUID{0xf4b1a599, 0x7266, 0x4319, [8]byte{0xa8, 0xca, 0xe7, 0x0a, 0xcb, 0x11, 0xe8, 0xcd}}
	subtypeIEEEFloat        = guid(3)
)

// waveFormat is WAVEFORMATEXTENSIBLE
// (https://learn.microsoft.com/windows/win32/api/mmreg/ns-mmreg-waveformatextensible);
// the fields fall where the packed C structure has them.
type waveFormat struct {
	tag, channels      uint16
	rate, bytesPerSec  uint32
	blockAlign, bits   uint16
	extraSize, validIn uint16
	channelMask        uint32
	subFormat          GUID
}

// HRESULTs of WASAPI that say what is wrong (audioclient.h).
const (
	audclntUnsupportedFormat HRESULT = -2004287480 // AUDCLNT_E_UNSUPPORTED_FORMAT
	eInvalidArg              HRESULT = -2147024809 // E_INVALIDARG
)

// ErrAudioFormat means the system cannot play the format asked for.
var ErrAudioFormat = errors.New("windows: sound format not supported")

// maxAudioFrames bounds the buffer the system reports.
const maxAudioFrames = 1 << 22

// AudioConfig describes a stream of interleaved float32 samples.
type AudioConfig struct {
	Rate, Channels int
	// ChannelMask names the speakers, as dwChannelMask of
	// WAVEFORMATEXTENSIBLE does.
	ChannelMask uint32
	// BufferHNS is the length of the buffer asked for, in 100 ns units.
	BufferHNS int64
	// Name is shown by the volume mixer; empty leaves the program's.
	Name string
}

// AudioOutput is one stream on the default output device. All its methods are
// called on the thread that opened it, which must stay locked to it.
type AudioOutput struct {
	client, render, clock, volume uintptr
	channels, rate                int
	frames                        uint32 // of the buffer
	frequency                     uint64 // units of the clock a second
	uninit                        bool
}

func audioError(what string, hr HRESULT) error {
	if !hr.Failed() {
		return nil
	}
	return fmt.Errorf("windows: %s: %w", what, hr)
}

// OpenAudioOutput opens a stopped stream on the default device.
func OpenAudioOutput(c AudioConfig) (_ *AudioOutput, err error) {
	a := &AudioOutput{channels: c.Channels, rate: c.Rate}
	// The multithreaded apartment; a thread already in another one is left
	// as it is.
	a.uninit = !CoInitialize(true).Failed()
	var enum, device uintptr
	defer func() {
		if device != 0 {
			Release(device)
		}
		if enum != 0 {
			Release(enum)
		}
		if err != nil {
			a.Close()
		}
	}()
	var hr HRESULT
	enum, hr = CoCreateInstance(&clsidMMDeviceEnumerator, &iidMMDeviceEnumerator)
	if err := audioError("MMDeviceEnumerator", hr); err != nil {
		return nil, err
	}
	// IMMDeviceEnumerator::GetDefaultAudioEndpoint(eRender, eConsole).
	if err := audioError("no output device", vtblInvoke(enum, 4, val(0), val(0), ref(&device))); err != nil {
		return nil, err
	}
	// IMMDevice::Activate(IID_IAudioClient, CLSCTX_INPROC_SERVER).
	if err := audioError("Activate", vtblInvoke(device, 3, ref(&iidAudioClient), val(1), val(0), ref(&a.client))); err != nil {
		return nil, err
	}
	align := c.Channels * 4
	format := waveFormat{
		tag: 0xfffe, channels: uint16(c.Channels), rate: uint32(c.Rate), bytesPerSec: uint32(c.Rate * align),
		blockAlign: uint16(align), bits: 32, extraSize: 22, validIn: 32,
		channelMask: c.ChannelMask, subFormat: subtypeIEEEFloat,
	}
	// IAudioClient::Initialize: shared mode, with the system converting the
	// rate and the channels
	// (https://learn.microsoft.com/windows/win32/coreaudio/audclnt-streamflags-xxx-constants).
	const autoConvert, defaultQuality = 0x80000000, 0x08000000
	args := []arg{val(0), val(autoConvert | defaultQuality)}
	// REFERENCE_TIME is 64 bits: two words on a 32-bit system.
	for _, t := range []int64{c.BufferHNS, 0} {
		args = append(args, val(uintptr(t)))
		if unsafe.Sizeof(uintptr(0)) == 4 {
			args = append(args, val(uintptr(t>>32)))
		}
	}
	args = append(args, ref(&format), val(0))
	switch hr := vtblInvoke(a.client, 3, args...); {
	case hr == audclntUnsupportedFormat || hr == eInvalidArg:
		return nil, fmt.Errorf("%w: %d channels at %d Hz (%v)", ErrAudioFormat, c.Channels, c.Rate, hr)
	case hr.Failed():
		return nil, audioError("Initialize", hr)
	}
	// IAudioClient::GetBufferSize.
	if err := audioError("GetBufferSize", vtblInvoke(a.client, 4, ref(&a.frames))); err != nil {
		return nil, err
	}
	if a.frames == 0 || a.frames > maxAudioFrames {
		return nil, fmt.Errorf("windows: a sound buffer of %d frames", a.frames)
	}
	// IAudioClient::GetService.
	for _, s := range []struct {
		iid *GUID
		out *uintptr
	}{{&iidAudioRenderClient, &a.render}, {&iidAudioClock, &a.clock}, {&iidAudioStreamVolume, &a.volume}} {
		if err := audioError("GetService", vtblInvoke(a.client, 14, ref(s.iid), ref(s.out))); err != nil {
			return nil, err
		}
	}
	// IAudioClock::GetFrequency.
	if err := audioError("GetFrequency", vtblInvoke(a.clock, 3, ref(&a.frequency))); err != nil {
		return nil, err
	}
	if a.frequency == 0 {
		return nil, errors.New("windows: a sound clock without a frequency")
	}
	if c.Name != "" {
		var session uintptr
		if !vtblInvoke(a.client, 14, ref(&iidAudioSessionControl), ref(&session)).Failed() && session != 0 {
			// IAudioSessionControl::SetDisplayName; the name is cosmetic.
			vtblInvoke(session, 5, elems(UTF16(c.Name)), val(0))
			Release(session)
		}
	}
	return a, nil
}

// Padding is how many frames of the buffer are still to be played.
func (a *AudioOutput) Padding() (int, error) {
	var n uint32
	// IAudioClient::GetCurrentPadding.
	if err := audioError("GetCurrentPadding", vtblInvoke(a.client, 6, ref(&n))); err != nil {
		return 0, err
	}
	return int(min(n, a.frames)), nil
}

// Write copies as many whole frames of p as the buffer has room for and
// returns their number.
func (a *AudioOutput) Write(p []float32) (int, error) {
	padding, err := a.Padding()
	if err != nil {
		return 0, err
	}
	n := min(len(p)/a.channels, int(a.frames)-padding)
	if n <= 0 {
		return 0, nil
	}
	var data uintptr
	// IAudioRenderClient::GetBuffer and ReleaseBuffer.
	if err := audioError("GetBuffer", vtblInvoke(a.render, 3, val(uintptr(n)), ref(&data))); err != nil {
		return 0, err
	}
	b := OSBytes(data, n*a.channels*4)
	if b == nil {
		VtblCall(a.render, 4, 0, 0)
		return 0, errors.New("windows: no sound buffer")
	}
	for i := range len(b) / 4 {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(p[i]))
	}
	if err := audioError("ReleaseBuffer", VtblCall(a.render, 4, uintptr(n), 0)); err != nil {
		return 0, err
	}
	return n, nil
}

// Start plays the buffer (IAudioClient::Start).
func (a *AudioOutput) Start() error { return audioError("Start", VtblCall(a.client, 10)) }

// Stop halts the stream, keeping the buffer and the position
// (IAudioClient::Stop).
func (a *AudioOutput) Stop() error { return audioError("Stop", VtblCall(a.client, 11)) }

// Reset empties a stopped stream and sets its position to zero
// (IAudioClient::Reset).
func (a *AudioOutput) Reset() error { return audioError("Reset", VtblCall(a.client, 12)) }

// Position is how many frames have reached the speakers since the last reset
// (https://learn.microsoft.com/windows/win32/api/audioclient/nf-audioclient-iaudioclock-getposition).
func (a *AudioOutput) Position() (int64, error) {
	var pos, at uint64
	if err := audioError("GetPosition", vtblInvoke(a.clock, 4, ref(&pos), ref(&at))); err != nil {
		return 0, err
	}
	rate := uint64(a.rate)
	return int64(pos/a.frequency*rate + pos%a.frequency*rate/a.frequency), nil
}

// SetVolume scales the amplitude of this stream alone, from 0 to 1
// (IAudioStreamVolume::SetAllVolumes).
func (a *AudioOutput) SetVolume(v float32) error {
	var n uint32
	if err := audioError("GetChannelCount", vtblInvoke(a.volume, 3, ref(&n))); err != nil {
		return err
	}
	if n == 0 || n > 64 {
		return fmt.Errorf("windows: a stream of %d channels", n)
	}
	levels := make([]float32, n)
	for i := range levels {
		levels[i] = v
	}
	return audioError("SetAllVolumes", vtblInvoke(a.volume, 6, val(uintptr(n)), elems(levels)))
}

// Close releases the stream.
func (a *AudioOutput) Close() {
	if a.client != 0 {
		a.Stop()
	}
	for _, p := range []*uintptr{&a.volume, &a.clock, &a.render, &a.client} {
		if *p != 0 {
			Release(*p)
			*p = 0
		}
	}
	if a.uninit {
		CoUninitialize()
		a.uninit = false
	}
}
