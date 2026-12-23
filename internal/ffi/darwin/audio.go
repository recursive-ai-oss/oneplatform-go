//go:build darwin && !ios && (amd64 || arm64)

package darwin

// Sound output through Audio Queue Services
// (https://developer.apple.com/documentation/audiotoolbox/audio-queue-services).
// The queue hands a buffer back on a thread of its own; the function given to
// it only marks the buffer, as a capture block does, and the caller looks at
// the mark when it polls.

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

func queueDoneAddr() uintptr

// streamBasicDescription is AudioStreamBasicDescription
// (CoreAudioBaseTypes.h).
type streamBasicDescription struct {
	sampleRate                                       float64
	formatID, formatFlags                            uint32
	bytesPerPacket, framesPerPacket, bytesPerFrame   uint32
	channelsPerFrame, bitsPerChannel, reservedToZero uint32
}

// audioTimeStamp is AudioTimeStamp (CoreAudioBaseTypes.h).
type audioTimeStamp struct {
	sampleTime      float64
	hostTime        uint64
	rateScalar      float64
	wordClockTime   uint64
	smpteTime       [24]byte
	flags, reserved uint32
}

// audioQueueBuffer is the start of AudioQueueBuffer (AudioQueue.h).
type audioQueueBuffer struct {
	capacity uint32
	data     uintptr
	size     uint32
	// userData is ours: the queue's function sets it to 1.
	userData uint64
}

// AudioError is an OSStatus an audio call answered.
type AudioError struct {
	Func   string
	Status int32
}

func (e *AudioError) Error() string { return fmt.Sprintf("darwin: %s: status %d", e.Func, e.Status) }

// ErrAudioFormat means the system cannot play the format asked for.
var ErrAudioFormat = errors.New("darwin: sound format not supported")

var audioFrameworks = sync.OnceValue(func() error {
	for _, name := range []string{"CoreAudio", "AudioToolbox"} {
		if err := LoadFramework(name); err != nil {
			return err
		}
	}
	for _, name := range []string{"AudioObjectGetPropertyData", "AudioQueueNewOutput", "AudioQueueAllocateBuffer",
		"AudioQueueEnqueueBuffer", "AudioQueueStart", "AudioQueuePause", "AudioQueueDispose",
		"AudioQueueSetParameter", "AudioQueueSetProperty", "AudioQueueGetCurrentTime"} {
		if symbol(name) == 0 {
			return errors.New("darwin: missing symbol " + name)
		}
	}
	return nil
})

// audioCall calls a function that answers an OSStatus.
func audioCall(name string, args []uintptr, floats ...float64) error {
	if status := int32(Func(name, args, floats...)); status != 0 {
		return &AudioError{name, status}
	}
	return nil
}

// HasAudioOutput reports whether there is a default output device
// (kAudioHardwarePropertyDefaultOutputDevice of the system object).
func HasAudioOutput() (bool, error) {
	if err := audioFrameworks(); err != nil {
		return false, err
	}
	// selector 'dOut', scope 'glob', element 0.
	address := [3]uint32{0x644f7574, 0x676c6f62, 0}
	var device, size uint32 = 0, 4
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&address)
	pin.Pin(&device)
	pin.Pin(&size)
	err := audioCall("AudioObjectGetPropertyData", []uintptr{1, uintptr(unsafe.Pointer(&address)), 0, 0,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&device))})
	return err == nil && device != 0, err
}

// maxAudioBuffer bounds one buffer of a queue.
const maxAudioBuffer = 64 << 20

// AudioQueue is an output queue of interleaved float32 samples.
type AudioQueue struct {
	queue   uintptr
	buffers []uintptr
}

// NewAudioQueue makes a queue on the default device with n buffers of size
// bytes. channelBitmap, when not 0, names the speakers with the bits of
// AudioChannelBitmap, which are those of WAVE.
func NewAudioQueue(rate, channels int, channelBitmap uint32, n, size int) (*AudioQueue, error) {
	if err := audioFrameworks(); err != nil {
		return nil, err
	}
	if rate <= 0 || channels <= 0 || channels > 64 || n <= 0 || n > 64 || size <= 0 || size > maxAudioBuffer {
		return nil, ErrAudioFormat
	}
	frame := uint32(channels * 4)
	format := streamBasicDescription{
		sampleRate: float64(rate),
		formatID:   0x6c70636d, // 'lpcm'
		// kAudioFormatFlagIsFloat | kAudioFormatFlagIsPacked
		formatFlags:    1 | 8,
		bytesPerPacket: frame, framesPerPacket: 1, bytesPerFrame: frame,
		channelsPerFrame: uint32(channels), bitsPerChannel: 32,
	}
	q := &AudioQueue{}
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&format)
	pin.Pin(&q.queue)
	// No run loop: the function runs on a thread of the queue's.
	if err := audioCall("AudioQueueNewOutput", []uintptr{uintptr(unsafe.Pointer(&format)), queueDoneAddr(), 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&q.queue))}); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAudioFormat, err)
	}
	if channelBitmap != 0 {
		// AudioChannelLayout: tag kAudioChannelLayoutTag_UseChannelBitmap,
		// the bitmap and no descriptions.
		layout := [3]uint32{1 << 16, channelBitmap, 0}
		pin.Pin(&layout)
		// kAudioQueueProperty_ChannelLayout 'aqcl'.
		if err := audioCall("AudioQueueSetProperty", []uintptr{q.queue, 0x6171636c, uintptr(unsafe.Pointer(&layout)), 12}); err != nil {
			q.Dispose()
			return nil, fmt.Errorf("%w: %w", ErrAudioFormat, err)
		}
	}
	for range n {
		var b uintptr
		pin.Pin(&b)
		if err := audioCall("AudioQueueAllocateBuffer", []uintptr{q.queue, uintptr(size), uintptr(unsafe.Pointer(&b))}); err != nil {
			q.Dispose()
			return nil, err
		}
		q.buffers = append(q.buffers, b)
	}
	return q, nil
}

// buffer is buffer i, in the queue's memory.
func (q *AudioQueue) buffer(i int) *audioQueueBuffer {
	return (*audioQueueBuffer)(foreign(q.buffers[i]))
}

// Buffer is the memory of buffer i, to fill while the queue does not hold it.
func (q *AudioQueue) Buffer(i int) []byte {
	b := q.buffer(i)
	if b.data == 0 || b.capacity > maxAudioBuffer {
		return nil
	}
	return unsafe.Slice((*byte)(foreign(b.data)), b.capacity)
}

// Enqueue hands the first size bytes of buffer i to the queue.
func (q *AudioQueue) Enqueue(i, size int) error {
	b := q.buffer(i)
	if size < 0 || size > int(b.capacity) {
		return errors.New("darwin: a sound buffer overfilled")
	}
	b.size = uint32(size)
	atomic.StoreUint64(&b.userData, 0)
	return audioCall("AudioQueueEnqueueBuffer", []uintptr{q.queue, q.buffers[i], 0, 0})
}

// Done reports whether the queue has handed buffer i back.
func (q *AudioQueue) Done(i int) bool { return atomic.LoadUint64(&q.buffer(i).userData) != 0 }

// Start plays the queue or goes on after Pause.
func (q *AudioQueue) Start() error { return audioCall("AudioQueueStart", []uintptr{q.queue, 0}) }

// Pause halts the queue, keeping its buffers.
func (q *AudioQueue) Pause() error { return audioCall("AudioQueuePause", []uintptr{q.queue}) }

// SampleTime is the queue's place on its own timeline, in frames. It reports
// false while the queue has none, as before it first starts.
func (q *AudioQueue) SampleTime() (float64, bool) {
	var t audioTimeStamp
	var pin runtime.Pinner
	defer pin.Unpin()
	pin.Pin(&t)
	err := audioCall("AudioQueueGetCurrentTime", []uintptr{q.queue, 0, uintptr(unsafe.Pointer(&t)), 0})
	// kAudioTimeStampSampleTimeValid
	if err != nil || t.flags&1 == 0 || math.IsNaN(t.sampleTime) {
		return 0, false
	}
	return t.sampleTime, true
}

// SetVolume scales the amplitude of the queue, from 0 to 1.
func (q *AudioQueue) SetVolume(v float32) error {
	// kAudioQueueParam_Volume; a Float32 is the low half of its register.
	return audioCall("AudioQueueSetParameter", []uintptr{q.queue, 1}, math.Float64frombits(uint64(math.Float32bits(v))))
}

// Dispose stops the queue at once and frees it with its buffers.
func (q *AudioQueue) Dispose() {
	if q.queue != 0 {
		Func("AudioQueueDispose", []uintptr{q.queue, 1})
		q.queue, q.buffers = 0, nil
	}
}
