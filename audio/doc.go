// Package audio plays float samples through the system's sound output.
//
//	s, err := audio.Open(audio.Format{Rate: 48000, Channels: 2})
//	if err != nil {
//		return err // ErrNoServer where there is nothing to play through
//	}
//	defer s.Close()
//	if _, err := s.Write(samples); err != nil {
//		return err
//	}
//	return s.Drain(ctx)
//
// On Linux it speaks the PulseAudio native protocol over the server's socket,
// which PulseAudio and PipeWire both serve. On Windows it plays through WASAPI
// in shared mode and on macOS through an Audio Queue, both on the default
// output device. Other systems answer [ErrUnsupported].
//
// The names of [WithAppName] and [WithName] reach the volume control on Linux.
// The Windows volume mixer has one entry for a program, which takes the name of
// [WithAppName]; macOS has none. When the default device changes, a stream
// moves with it on Linux and macOS; on Windows it stays on the device it was
// opened on until that one is gone.
//
// Nothing runs and nothing wakes while a stream is paused or has nothing to
// play. On Linux the package waits on the socket, and asks the server for its
// timing only when [Stream.Position] is called; on Windows and macOS it looks
// at the system's queue every few milliseconds, and only while sound plays.
package audio
