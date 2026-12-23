package pulse

import (
	"bytes"
	"encoding/hex"
	"math"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
)

func recorded(t testing.TB) map[string][]byte {
	file, err := os.ReadFile("testdata/recorded.txt")
	if err != nil {
		t.Fatal(err)
	}
	frames := map[string][]byte{}
	for line := range strings.Lines(string(file)) {
		if f := strings.Fields(line); len(f) == 3 && !strings.HasPrefix(line, "#") {
			if frames[f[0]], err = hex.DecodeString(f[2]); err != nil {
				t.Fatal(err)
			}
		}
	}
	return frames
}

// What this client builds is, byte for byte, what paplay sent for its stream,
// and what the server sent is read as it was meant.
func TestRecorded(t *testing.T) {
	frames := recorded(t)
	message := func(command, tag uint32, body writer) []byte {
		var m writer
		m.u32(command)
		m.u32(tag)
		return append(m, body...)
	}
	var channel writer
	channel.u32(0)
	for name, got := range map[string][]byte{
		"create": message(cmdCreatePlayback, 2, playbackBody(3 /* signed 16-bit */, 2, 44100, math.MaxUint32, false,
			"media.format", "WAV (Microsoft)", "application.name", "paplay", "media.name", "/tmp/tmp.M7lBJUtIFk/t.wav")),
		"drain":  message(cmdDrain, 3, channel),
		"delete": message(cmdDeletePlayback, 4, channel),
	} {
		if !bytes.Equal(got, frames[name]) {
			t.Errorf("%s:\n got %x\nwant %x", name, got, frames[name])
		}
	}
	r := reader{b: frames["created"][10:]}
	if channel, index, wanted := r.u32(), r.u32(), r.u32(); r.err != nil || channel != 0 || index != 95 || wanted != 352800 {
		t.Error(channel, index, wanted, r.err)
	}
	// A stream that has ended asks the server for nothing more.
	s := &Stream{pending: map[uint32]func(answer){}, failed: ErrDisconnected}
	s.room = sync.NewCond(&s.mu)
	for _, name := range []string{"started", "request", "underflow"} {
		if err := s.handle(frames[name]); err != nil {
			t.Error(name, err)
		}
	}
	if s.wanted != 0x1d68 {
		t.Error("wanted", s.wanted)
	}
}

// sent is the frame a stream of two channels puts on the socket when f runs,
// with tag as the request's number.
func sent(t *testing.T, tag uint32, f func(*Stream)) []byte {
	t.Helper()
	client, server := net.Pipe()
	defer server.Close()
	s := &Stream{conn: client, index: 55, frameBytes: 8, tag: tag - 1, pending: map[uint32]func(answer){}}
	s.room = sync.NewCond(&s.mu)
	done := make(chan struct{})
	go func() { defer close(done); f(s) }()
	p, err := readControl(server)
	s.fail(ErrDisconnected)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The requests made while playing are those the stock library sent.
func TestRecordedRequests(t *testing.T) {
	frames := recorded(t)
	// The recording set the two channels apart; this client sets them alike.
	volume := append([]byte(nil), frames["volume"]...)
	copy(volume[len(volume)-4:], volume[len(volume)-8:])
	for name, c := range map[string]struct {
		tag  uint32
		do   func(*Stream)
		want []byte
	}{
		"cork":   {19, func(s *Stream) { s.Pause(true) }, frames["cork"]},
		"flush":  {44, func(s *Stream) { s.Flush() }, frames["flush"]},
		"volume": {63, func(s *Stream) { s.SetVolume(0.125) }, volume},
		"mute":   {65, func(s *Stream) { s.SetMuted(true) }, frames["mute"]},
	} {
		if got := sent(t, c.tag, c.do); !bytes.Equal(got, c.want) {
			t.Errorf("%s:\n got %x\nwant %x", name, got, c.want)
		}
	}
	// The time in a latency request is the clock's.
	got := sent(t, 6, func(s *Stream) { s.measure() })
	if want := frames["latency"]; len(got) != len(want) || !bytes.Equal(got[:len(got)-8], want[:len(want)-8]) {
		t.Errorf("latency:\n got %x\nwant %x", got, want)
	}
	// Its answer: 0x6078 bytes written, 0x1d68 read, 725 us in the device,
	// playing.
	s := &Stream{rate: 44100, frameBytes: 8}
	s.timing(answer{body: frames["timing"][10:]}, 0x6078/8, 0)
	if want := int64(0x1d68/8 - 725*44100/1000000); !s.playing || s.heard != want {
		t.Error("heard", s.heard, "want", want, s.playing)
	}
}
