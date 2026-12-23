package pulse

import (
	"recursiveai.org/go/oneplatform/internal/errs"

	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"sync"
	"time"
)

// Errors of a [Stream].
var (
	ErrNoServer     = errs.Unsupported("audio: no sound server")
	ErrDisconnected = errors.New("audio: sound server connection lost")
	ErrFlushed      = errors.New("audio: stream flushed")
)

// Commands, as the first value of a control message.
const (
	cmdError          = 0
	cmdReply          = 2
	cmdCreatePlayback = 3
	cmdDeletePlayback = 4
	cmdAuth           = 8
	cmdSetClientName  = 9
	cmdDrain          = 12
	cmdLatency        = 14
	cmdSetVolume      = 37
	cmdCork           = 41
	cmdFlush          = 42
	cmdRequest        = 61
	cmdUnderflow      = 63
	cmdSetMute        = 69
	cmdStarted        = 86
)

const (
	protocolVersion = 35
	control         = 0xffffffff // the channel of control messages
	float32LE       = 5
	volumeNorm      = 0x10000 // unchanged volume
	// The bounds of what a server can make the client hold.
	maxControl = 64 << 10
	maxRequest = 16 << 20
	maxBlock   = 32 << 10 // samples sent in one frame, in bytes
)

// replyTimeout is how long a server has to answer anything but a drain.
const replyTimeout = 5 * time.Second

// Config says what stream to make.
type Config struct {
	Socket         string // the server's unix socket
	Cookie         []byte // 256 bytes of the server's cookie, or nil
	App, Name      string
	Rate, Channels int
	Latency        time.Duration
}

type answer struct {
	body []byte
	err  error
}

// Stream is a connection that plays one stream.
type Stream struct {
	conn       net.Conn
	rate       int
	frameBytes int
	channel    uint32
	index      uint32

	// send orders everything written to the socket, so that no samples of
	// before a flush follow it.
	send sync.Mutex

	mu      sync.Mutex
	room    *sync.Cond // the server asked for more, or writing has to end
	wanted  int        // bytes the server has asked for
	failed  error
	tag     uint32
	pending map[uint32]func(answer)
	flushes uint64
	sent    int64 // frames sent since the last flush
	corked  bool

	// The last timing: frames heard at the time at.
	timed, asking, playing bool
	// again is set when what was asked for is out of date before it came.
	again       bool
	at          time.Time
	heard, told int64
}

// speakers holds, for 1 to 8 channels in the order of WAVE, the channel map in
// the server's numbering of speaker positions: 0 mono, 1 front left, 2 front
// right, 3 front centre, 4 rear centre, 5 rear left, 6 rear right, 7 low
// frequency, 10 side left, 11 side right.
var speakers = [9][]byte{
	1: {0},
	2: {1, 2},
	3: {1, 2, 3},
	4: {1, 2, 5, 6},
	5: {1, 2, 3, 5, 6},
	6: {1, 2, 3, 7, 5, 6},
	7: {1, 2, 3, 7, 4, 10, 11},
	8: {1, 2, 3, 7, 5, 6, 10, 11},
}

// playbackBody asks for a stream on the default device, followed when that
// changes: target is the most bytes queued, or all ones for the server's
// choice, and whole says that it bounds the latency of the whole path.
func playbackBody(format byte, channels, rate int, target uint32, whole bool, props ...string) writer {
	var m writer
	m.sampleSpec(format, channels, rate)
	m.channelMap(speakers[channels])
	m.u32(control) // no sink index
	m.null()       // and no sink name
	m.u32(math.MaxUint32)
	m.boolean(false) // corked
	m.u32(target)
	m.u32(math.MaxUint32) // prebuffer: the server's choice
	m.u32(math.MaxUint32) // smallest request: the server's choice
	m.u32(0)              // synchronisation group
	m.cvolume(channels, volumeNorm)
	for range 7 {
		m.boolean(false) // no remap, no remix, fixed format, rate, channels, no move, variable rate
	}
	m.boolean(false) // muted
	m.boolean(whole) // the latency asked for is that of the whole path
	m.props(props...)
	for range 7 {
		m.boolean(false) // volume set, early requests, muted set, inhibit suspend, fail on suspend, relative volume, passthrough
	}
	m.u8(0) // no formats beside the sample spec
	return m
}

// Dial connects to the server and makes the stream.
func Dial(c Config) (*Stream, error) {
	conn, err := net.DialTimeout("unix", c.Socket, replyTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoServer, err)
	}
	s, err := start(conn, c)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("%w: %w", ErrNoServer, err)
	}
	return s, nil
}

// start does the handshake on a connection and makes the stream.
func start(conn net.Conn, c Config) (*Stream, error) {
	s := &Stream{conn: conn, rate: c.Rate, frameBytes: 4 * c.Channels, pending: map[uint32]func(answer){}}
	s.room = sync.NewCond(&s.mu)
	go s.receive()

	var auth writer
	auth.u32(protocolVersion)
	cookie := make([]byte, 256)
	copy(cookie, c.Cookie)
	auth.arbitrary(cookie)
	body, err := s.call(cmdAuth, auth)
	if err != nil {
		return nil, err
	}
	r := reader{b: body}
	// The high bits of the server's version are flags for shared memory, which
	// this client does not use. Version 32 is what the layouts below need.
	if v := r.u32() & 0xffff; r.err != nil || v < 32 {
		return nil, fmt.Errorf("pulse: server speaks protocol version %d", v)
	}

	var name writer
	name.props("application.name", c.App)
	if _, err := s.call(cmdSetClientName, name); err != nil {
		return nil, err
	}

	// The most the queue holds, and how much the server asks for at a time.
	target := int(int64(c.Latency) * int64(c.Rate) / int64(time.Second))
	target = max(target, 64) * s.frameBytes
	m := playbackBody(float32LE, c.Channels, c.Rate, uint32(target), true, "media.name", c.Name)
	body, err = s.call(cmdCreatePlayback, m)
	if err != nil {
		return nil, err
	}
	r = reader{b: body}
	channel, index, missing := r.u32(), r.u32(), r.u32()
	if r.err != nil {
		return nil, r.err
	}
	s.mu.Lock()
	s.channel, s.index = channel, index
	// A request may have come between the reply and here.
	s.wanted = min(s.wanted+int(min(missing, maxRequest)), maxRequest)
	s.mu.Unlock()
	return s, nil
}

// fail ends the stream with err and wakes everything that waits.
func (s *Stream) fail(err error) {
	s.mu.Lock()
	if s.failed == nil {
		s.failed = err
	}
	pending := s.pending
	s.pending = map[uint32]func(answer){}
	s.room.Broadcast()
	s.mu.Unlock()
	s.conn.Close()
	for _, done := range pending {
		done(answer{err: err})
	}
}

// receive reads the server's messages until the connection ends.
func (s *Stream) receive() {
	for {
		p, err := readControl(s.conn)
		if err == nil {
			err = s.handle(p)
		}
		if err != nil {
			s.fail(fmt.Errorf("%w: %w", ErrDisconnected, err))
			return
		}
	}
}

// readControl reads one frame. A frame begins with its length, its channel, an
// offset in two halves and flags, all big-endian 32-bit numbers. A playback
// client is only ever sent control messages.
func readControl(r io.Reader) ([]byte, error) {
	var h [20]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n, channel := binary.BigEndian.Uint32(h[:]), binary.BigEndian.Uint32(h[4:])
	if channel != control || n > maxControl {
		return nil, fmt.Errorf("%w: frame of %d bytes on channel %d", ErrMalformed, n, channel)
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return nil, err
	}
	return p, nil
}

// handle acts on one control message: a command, the tag of the request it
// answers, and the rest.
func (s *Stream) handle(p []byte) error {
	r := reader{b: p}
	command, tag := r.u32(), r.u32()
	if r.err != nil {
		return r.err
	}
	switch command {
	case cmdReply, cmdError:
		a := answer{body: r.b}
		if command == cmdError {
			a.err = fmt.Errorf("pulse: server error %d", r.u32())
		}
		s.mu.Lock()
		done := s.pending[tag]
		delete(s.pending, tag)
		s.mu.Unlock()
		if done != nil {
			done(a)
		}
	case cmdRequest:
		_, n := r.u32(), r.u32()
		if r.err != nil {
			return r.err
		}
		s.mu.Lock()
		s.wanted = min(s.wanted+int(min(n, maxRequest)), maxRequest)
		s.room.Broadcast()
		s.mu.Unlock()
	case cmdStarted, cmdUnderflow:
		// Sound began or ran out: the timing is asked for, so that the
		// position is right even for a caller that has not been asking.
		s.mu.Lock()
		s.timed = false
		s.refresh()
		s.mu.Unlock()
	}
	return nil
}

// frame writes one frame. The caller holds send.
func (s *Stream) frame(channel uint32, p []byte) error {
	b := make([]byte, 20, 20+len(p))
	binary.BigEndian.PutUint32(b, uint32(len(p)))
	binary.BigEndian.PutUint32(b[4:], channel)
	s.conn.SetWriteDeadline(time.Now().Add(replyTimeout))
	_, err := s.conn.Write(append(b, p...))
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrDisconnected, err)
		s.fail(err)
	}
	return err
}

// request sends a command; done is called once, with the answer or the reason
// there is none. The caller holds send.
func (s *Stream) request(command uint32, body writer, done func(answer)) error {
	s.mu.Lock()
	if err := s.failed; err != nil {
		s.mu.Unlock()
		return err
	}
	s.tag++
	tag := s.tag
	s.pending[tag] = done
	s.mu.Unlock()
	var m writer
	m.u32(command)
	m.u32(tag)
	return s.frame(control, append(m, body...))
}

// wait turns the answer on ch into the result of a call. A server that does
// not answer in time is given up.
func (s *Stream) wait(ch <-chan answer) ([]byte, error) {
	t := time.NewTimer(replyTimeout)
	defer t.Stop()
	select {
	case a := <-ch:
		return a.body, a.err
	case <-t.C:
		s.fail(fmt.Errorf("%w: no answer", ErrDisconnected))
		a := <-ch
		return a.body, a.err
	}
}

func (s *Stream) call(command uint32, body writer) ([]byte, error) {
	ch := make(chan answer, 1)
	s.send.Lock()
	err := s.request(command, body, func(a answer) { ch <- a })
	s.send.Unlock()
	if err != nil {
		return nil, err
	}
	return s.wait(ch)
}

// onStream is a command body that begins with the stream's channel.
func (s *Stream) onStream() writer {
	var m writer
	m.u32(s.channel)
	return m
}

// Write queues whole frames of interleaved samples, waiting for room.
func (s *Stream) Write(p []float32) (int, error) {
	channels := s.frameBytes / 4
	done := 0
	var b []byte
	s.mu.Lock()
	flushes := s.flushes
	s.mu.Unlock()
	for len(p)-done >= channels {
		s.mu.Lock()
		for s.failed == nil && s.flushes == flushes && s.wanted < s.frameBytes {
			s.room.Wait()
		}
		err, stale := s.failed, s.flushes != flushes
		n := min(s.wanted, maxBlock, (len(p)-done)*4) / s.frameBytes
		s.mu.Unlock()
		if err != nil {
			return done, err
		}
		if stale {
			return done, ErrFlushed
		}
		b = b[:0]
		for _, v := range p[done : done+n*channels] {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		s.send.Lock()
		s.mu.Lock()
		stale = s.flushes != flushes
		if !stale {
			s.wanted -= len(b)
			s.sent += int64(n)
		}
		s.mu.Unlock()
		if !stale {
			err = s.frame(s.channel, b)
		}
		s.send.Unlock()
		if stale {
			return done, ErrFlushed
		}
		if err != nil {
			return done, err
		}
		done += n * channels
	}
	return done, nil
}

// Pause stops or resumes playing.
func (s *Stream) Pause(pause bool) error {
	m := s.onStream()
	m.boolean(pause)
	_, err := s.call(cmdCork, m)
	if err == nil {
		s.mu.Lock()
		s.corked, s.timed = pause, false
		s.mu.Unlock()
		// Where the sound stopped, or starts from, is known only now.
		err = s.measure()
	}
	return err
}

// Flush discards what is queued.
func (s *Stream) Flush() error {
	ch := make(chan answer, 1)
	s.send.Lock()
	s.mu.Lock()
	s.flushes++
	s.sent, s.heard, s.told, s.timed = 0, 0, 0, false
	s.room.Broadcast()
	s.mu.Unlock()
	err := s.request(cmdFlush, s.onStream(), func(a answer) { ch <- a })
	s.send.Unlock()
	if err != nil {
		return err
	}
	_, err = s.wait(ch)
	return err
}

// Drain waits until the queue has been played out.
func (s *Stream) Drain(ctx context.Context) error {
	ch := make(chan answer, 1)
	s.send.Lock()
	err := s.request(cmdDrain, s.onStream(), func(a answer) { ch <- a })
	s.send.Unlock()
	if err != nil {
		return err
	}
	select {
	case a := <-ch:
		if a.err == nil {
			s.mu.Lock()
			s.heard, s.told, s.timed, s.playing = s.sent, s.sent, true, false
			s.at = time.Now()
			s.mu.Unlock()
		}
		return a.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SetVolume sets the stream's volume as a factor on the samples, 0 to 1. The
// server's volume numbers are the cube root of that factor (see the reference
// of pa_sw_volume_from_linear).
func (s *Stream) SetVolume(v float64) error {
	var m writer
	m.u32(s.index)
	m.cvolume(s.frameBytes/4, uint32(math.Round(math.Cbrt(v)*volumeNorm)))
	_, err := s.call(cmdSetVolume, m)
	return err
}

// SetMuted mutes the stream or not.
func (s *Stream) SetMuted(muted bool) error {
	var m writer
	m.u32(s.index)
	m.boolean(muted)
	_, err := s.call(cmdSetMute, m)
	return err
}

// How old a timing may be before the server is asked again.
const (
	timingFresh   = 100 * time.Millisecond
	timingWaiting = 10 * time.Millisecond // before sound starts
)

// Heard is how many frames have been heard since the stream began or was last
// flushed. It does not wait: when its last answer from the server is old it
// asks again and, meanwhile, counts on from that answer.
func (s *Stream) Heard() int64 {
	s.mu.Lock()
	age := time.Since(s.at)
	n := s.heard
	if s.timed && s.playing && !s.corked {
		n += int64(age.Seconds() * float64(s.rate))
	}
	n = max(min(n, s.sent), s.told)
	s.told = n
	limit := timingFresh
	if !s.timed || !s.playing {
		limit = timingWaiting
	}
	if !s.corked && (!s.timed || age > limit) && !s.asking {
		s.refresh()
	}
	s.mu.Unlock()
	return n
}

// refresh asks for the timing without waiting. The caller holds mu.
func (s *Stream) refresh() {
	switch {
	case s.failed != nil:
	case s.asking:
		s.again = true
	default:
		s.asking = true
		// Off the caller's goroutine: a socket that takes no more must not
		// hold up whoever draws by this clock.
		go s.askTiming()
	}
}

func (s *Stream) latencyBody() writer {
	m := s.onStream()
	now := time.Now()
	m.timeval(uint32(now.Unix()), uint32(now.Nanosecond()/1000))
	return m
}

// measure asks for the timing and waits for it.
func (s *Stream) measure() error {
	ch := make(chan answer, 1)
	s.send.Lock()
	s.mu.Lock()
	sent, flushes := s.sent, s.flushes
	s.mu.Unlock()
	err := s.request(cmdLatency, s.latencyBody(), func(a answer) { ch <- a })
	s.send.Unlock()
	if err != nil {
		return err
	}
	body, err := s.wait(ch)
	if err == nil {
		s.timing(answer{body: body}, sent, flushes)
	}
	return err
}

func (s *Stream) askTiming() {
	s.send.Lock()
	s.mu.Lock()
	sent, flushes := s.sent, s.flushes
	s.mu.Unlock()
	err := s.request(cmdLatency, s.latencyBody(), func(a answer) {
		s.timing(a, sent, flushes)
		s.mu.Lock()
		s.asking = false
		if s.again {
			s.again = false
			s.refresh()
		}
		s.mu.Unlock()
	})
	s.send.Unlock()
	if err != nil {
		s.mu.Lock()
		s.asking = false
		s.mu.Unlock()
	}
}

// timing takes the answer to a latency request made when sent frames had been
// sent: the server has read all of them when it answers.
func (s *Stream) timing(a answer, sent int64, flushes uint64) {
	r := reader{b: a.body}
	latency := r.usec()
	r.usec() // of a recording source
	playing := r.boolean()
	r.timeval()
	r.timeval()
	write, read := r.s64(), r.s64()
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.err != nil || r.err != nil || s.flushes != flushes {
		return
	}
	queued := max(min(write-read, maxRequest*16), 0) / int64(s.frameBytes)
	held := int64(min(latency, 10e6)) * int64(s.rate) / 1e6
	s.heard = max(sent-queued-held, 0)
	s.playing, s.timed, s.at = playing, true, time.Now()
}

// Close ends the stream and the connection.
func (s *Stream) Close() error {
	s.send.Lock()
	// The server ends the streams of a closed connection, so no answer is
	// waited for.
	s.request(cmdDeletePlayback, s.onStream(), func(answer) {})
	s.send.Unlock()
	s.fail(ErrDisconnected)
	return nil
}
