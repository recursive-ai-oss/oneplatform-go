//go:build windows

package windows

// Speech synthesis with SAPI 5
// (https://learn.microsoft.com/previous-versions/windows/desktop/ee125663(v=vs.85)).
// The vtable indices follow the declaration order of sapi.h.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unsafe"
)

var (
	clsidSpVoice               = GUID{0x96749377, 0x3391, 0x11d2, [8]byte{0x9e, 0xe3, 0x00, 0xc0, 0x4f, 0x79, 0x73, 0x96}}
	iidISpVoice                = GUID{0x6c44df74, 0x72b9, 0x4992, [8]byte{0xa1, 0xec, 0xef, 0x99, 0x6e, 0x04, 0x22, 0xd4}}
	clsidSpObjectTokenCategory = GUID{0xa910187f, 0x0c7a, 0x45ac, [8]byte{0x92, 0xcc, 0x59, 0xed, 0xaf, 0xb7, 0x7b, 0x53}}
	iidISpObjectTokenCategory  = GUID{0x2d3d3845, 0x39af, 0x4850, [8]byte{0xbb, 0xf9, 0x40, 0xb4, 0x97, 0x80, 0x01, 0x1d}}
	clsidSpStream              = GUID{0x715d9c59, 0x4442, 0x11d2, [8]byte{0x96, 0x05, 0x00, 0xc0, 0x4f, 0x8e, 0xe6, 0x28}}
	iidISpStream               = GUID{0x12e3cca9, 0x7518, 0x44c5, [8]byte{0xa5, 0xe7, 0xba, 0x5a, 0x79, 0xcb, 0x92, 0x9e}}
	spdfidWaveFormatEx         = GUID{0xc31adbae, 0x527f, 0x4ff5, [8]byte{0xa2, 0x30, 0xf6, 0x2b, 0xb6, 0x1f, 0xf7, 0x0c}}

	pCreateStreamOnHGlobal = lazy(ole32, "CreateStreamOnHGlobal")
	pLCIDToLocaleName      = lazy(kernel32, "LCIDToLocaleName")
	pWaveOutGetNumDevs     = lazy(systemLibrary("winmm.dll"), "waveOutGetNumDevs")
)

// spEvent is SPEVENT.
type spEvent struct {
	id     uint16
	_      uint16 // elParamType
	stream uint32
	_      uint64 // ullAudioStreamOffset
	wParam uintptr
	lParam uintptr
}

// SPEVENTENUM values asked for.
const (
	speiStartInputStream = 1
	speiEndInputStream   = 2
	speiWordBoundary     = 5
)

// SpeechEventKind is what a SpeechEvent reports.
type SpeechEventKind uint8

// The kinds of speech events.
const (
	SpeechStarted SpeechEventKind = iota + 1
	SpeechWord
	SpeechEnded
)

// SpeechEvent is something the voice did with a stream.
type SpeechEvent struct {
	Kind   SpeechEventKind
	Stream uint32 // the number Speak returned
	// Index and Length locate the word, in UTF-16 units of the text.
	Index, Length int
}

// SpeechVoice is one installed voice.
type SpeechVoice struct {
	ID, Name, Language string
}

// Voice is an SpVoice object. All its methods are called on the thread that
// made it, which is in a COM apartment.
type Voice struct {
	voice, stream uintptr
	defaultToken  uintptr
}

func speechError(what string, hr HRESULT) error {
	if !hr.Failed() {
		return nil
	}
	return fmt.Errorf("windows: %s: %w", what, hr)
}

// NewVoice makes a voice that reports word boundaries.
func NewVoice() (*Voice, error) {
	v := &Voice{}
	obj, hr := CoCreateInstance(&clsidSpVoice, &iidISpVoice)
	if err := speechError("SpVoice", hr); err != nil {
		return nil, err
	}
	v.voice = obj
	// SPFEI(n) is the bit n with the two flag bits 30 and 33 that mark a mask.
	const interest = uint64(1<<speiStartInputStream|1<<speiEndInputStream|1<<speiWordBoundary) | 1<<30 | 1<<33
	// SetInterest takes two 64-bit masks: the events of interest, and those
	// that are queued.
	var args []arg
	for range 2 {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			mask := interest
			args = append(args, val(uintptr(mask)))
		} else {
			args = append(args, val(uintptr(interest&0xffffffff)), val(uintptr(interest>>32)))
		}
	}
	// ISpNotifySource::SetNotifyWin32Event, then ISpEventSource::SetInterest.
	if err := speechError("SetNotifyWin32Event", VtblCall(v.voice, 7)); err != nil {
		v.Close()
		return nil, err
	}
	if err := speechError("SetInterest", vtblInvoke(v.voice, 10, args...)); err != nil {
		v.Close()
		return nil, err
	}
	// ISpVoice::GetVoice: a machine without voices has none.
	vtblInvoke(v.voice, 19, ref(&v.defaultToken))
	return v, nil
}

// Silence sends what is spoken from now on into memory instead of a device.
// Call it before each utterance: the memory of the last one is then freed.
func (v *Voice) Silence() error {
	var memory uintptr
	r, _ := pCreateStreamOnHGlobal.invoke(val(0), val(1), ref(&memory))
	if err := speechError("CreateStreamOnHGlobal", HRESULT(int32(r))); err != nil {
		return err
	}
	defer Release(memory)
	stream, hr := CoCreateInstance(&clsidSpStream, &iidISpStream)
	if err := speechError("SpStream", hr); err != nil {
		return err
	}
	// WAVEFORMATEX: 16-bit mono PCM at 22050 Hz.
	format := struct {
		tag, channels      uint16
		rate, bytesPerSec  uint32
		align, bits, extra uint16
	}{1, 1, 22050, 44100, 2, 16, 0}
	// ISpStream::SetBaseStream, ISpVoice::SetOutput.
	err := speechError("SetBaseStream", vtblInvoke(stream, 15, val(memory), ref(&spdfidWaveFormatEx), ref(&format)))
	if err == nil {
		err = speechError("SetOutput", VtblCall(v.voice, 13, stream, 1))
	}
	if err != nil {
		Release(stream)
		return err
	}
	if v.stream != 0 {
		Release(v.stream)
	}
	v.stream = stream
	return nil
}

// HasAudioOutput reports whether there is a device to play on.
func HasAudioOutput() bool { r, _ := pWaveOutGetNumDevs.Call(); return uint32(r) > 0 }

// Speak queues text behind what is spoken, without waiting, and returns the
// number its events carry (ISpVoice::Speak with SPF_ASYNC and
// SPF_IS_NOT_XML).
func (v *Voice) Speak(text string) (uint32, error) {
	var stream uint32
	err := speechError("Speak", vtblInvoke(v.voice, 20, elems(UTF16(text)), val(1|16), ref(&stream)))
	return stream, err
}

// Purge stops the voice and discards what is queued (SPF_PURGEBEFORESPEAK).
func (v *Voice) Purge() { VtblCall(v.voice, 20, 0, 1|2, 0) }

// Pause and Resume hold the voice and let it go on; calls are counted.
func (v *Voice) Pause() { VtblCall(v.voice, 16) }

// Resume ends one Pause.
func (v *Voice) Resume() { VtblCall(v.voice, 17) }

// SetRate sets the speed, -10 to 10.
func (v *Voice) SetRate(rate int) { VtblCall(v.voice, 28, uintptr(min(max(rate, -10), 10))) }

// SetVolume sets the loudness, 0 to 100.
func (v *Voice) SetVolume(volume int) { VtblCall(v.voice, 30, uintptr(min(max(volume, 0), 100))) }

// maxSpeechEvents bounds one poll.
const maxSpeechEvents = 64

// Events takes what has happened since the last call (ISpEventSource::GetEvents).
func (v *Voice) Events() []SpeechEvent {
	var out []SpeechEvent
	for range 64 {
		var events [maxSpeechEvents]spEvent
		var n uint32
		if vtblInvoke(v.voice, 11, val(maxSpeechEvents), elems(events[:]), ref(&n)).Failed() || n == 0 {
			break
		}
		for _, e := range events[:min(n, maxSpeechEvents)] {
			switch e.id {
			case speiStartInputStream:
				out = append(out, SpeechEvent{Kind: SpeechStarted, Stream: e.stream})
			case speiEndInputStream:
				out = append(out, SpeechEvent{Kind: SpeechEnded, Stream: e.stream})
			case speiWordBoundary:
				out = append(out, SpeechEvent{Kind: SpeechWord, Stream: e.stream,
					Index: int(uint32(e.lParam)), Length: int(uint32(e.wParam))})
			}
		}
	}
	return out
}

// taskString reads and frees a string the system allocated.
func taskString(p uintptr) string {
	if p == 0 {
		return ""
	}
	defer pCoTaskMemFree.Call(p)
	var u []uint16
	for i := range uintptr(4096) {
		c := Load[uint16](p + i*2)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return FromUTF16(u)
}

// maxVoices bounds the voices listed.
const maxVoices = 1024

// eachVoice calls f with every installed voice token until it returns false.
func eachVoice(f func(token uintptr, voice SpeechVoice) bool) error {
	category, hr := CoCreateInstance(&clsidSpObjectTokenCategory, &iidISpObjectTokenCategory)
	if err := speechError("SpObjectTokenCategory", hr); err != nil {
		return err
	}
	defer Release(category)
	// ISpObjectTokenCategory::SetId and EnumTokens.
	id := UTF16(`HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Speech\Voices`)
	if err := speechError("SetId", vtblInvoke(category, 15, elems(id), val(0))); err != nil {
		return err
	}
	var enum uintptr
	if err := speechError("EnumTokens", vtblInvoke(category, 18, val(0), val(0), ref(&enum))); err != nil {
		return err
	}
	if enum == 0 {
		return errors.New("windows: no list of voices")
	}
	defer Release(enum)
	for range maxVoices {
		var token uintptr
		var n uint32
		// IEnumSpObjectTokens::Next.
		if vtblInvoke(enum, 3, val(1), ref(&token), ref(&n)).Failed() || n != 1 || token == 0 {
			break
		}
		more := f(token, describeVoice(token))
		Release(token)
		if !more {
			break
		}
	}
	return nil
}

func tokenID(token uintptr) string {
	var p uintptr
	vtblInvoke(token, 16, ref(&p)) // ISpObjectToken::GetId
	return taskString(p)
}

func describeVoice(token uintptr) SpeechVoice {
	voice := SpeechVoice{ID: tokenID(token)}
	// ISpDataKey::GetStringValue: the default value is the description.
	var name uintptr
	vtblInvoke(token, 6, val(0), ref(&name))
	voice.Name = taskString(name)
	var attributes uintptr
	// ISpDataKey::OpenKey.
	if vtblInvoke(token, 9, elems(UTF16("Attributes")), ref(&attributes)).Failed() || attributes == 0 {
		return voice
	}
	defer Release(attributes)
	var language uintptr
	vtblInvoke(attributes, 6, elems(UTF16("Language")), ref(&language))
	// Language identifiers in hexadecimal, the first the voice's own.
	first, _, _ := strings.Cut(taskString(language), ";")
	if lcid, err := strconv.ParseUint(first, 16, 32); err == nil {
		var name [85]uint16 // LOCALE_NAME_MAX_LENGTH
		if r, _ := pLCIDToLocaleName.invoke(val(uintptr(lcid)), elems(name[:]), val(85), val(0)); r != 0 {
			voice.Language = FromUTF16(name[:])
		}
	}
	return voice
}

// Voices lists the installed voices and the id of the one a new voice has.
func (v *Voice) Voices() (voices []SpeechVoice, defaultID string, err error) {
	err = eachVoice(func(_ uintptr, voice SpeechVoice) bool {
		voices = append(voices, voice)
		return true
	})
	if v.defaultToken != 0 {
		defaultID = tokenID(v.defaultToken)
	}
	return voices, defaultID, err
}

// SetVoice speaks with the voice of id from now on; "" is the default.
func (v *Voice) SetVoice(id string) {
	if id == "" {
		if v.defaultToken != 0 {
			VtblCall(v.voice, 18, v.defaultToken)
		}
		return
	}
	eachVoice(func(token uintptr, voice SpeechVoice) bool {
		if voice.ID != id {
			return true
		}
		VtblCall(v.voice, 18, token) // ISpVoice::SetVoice
		return false
	})
}

// Close stops the voice and releases it.
func (v *Voice) Close() {
	if v.voice != 0 {
		v.Purge()
	}
	for _, p := range []*uintptr{&v.defaultToken, &v.voice, &v.stream} {
		if *p != 0 {
			Release(*p)
			*p = 0
		}
	}
}
