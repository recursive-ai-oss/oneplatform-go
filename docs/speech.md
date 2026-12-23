# Text to speech

```go
package main

import (
	"log"

	"recursiveai.org/go/oneplatform/speech"
)

func main() {
	done := make(chan struct{}, 1)
	s := speech.New(func(e speech.Event) {
		switch e.Type {
		case speech.End:
			done <- struct{}{}
		case speech.Error:
			log.Print("not spoken: ", e.Code)
			done <- struct{}{}
		}
	})
	defer s.Close()
	s.Speak(speech.Utterance{Text: "Hello, world", Lang: "en-US"})
	<-done
}
```

On macOS events arrive only while the main run loop turns, so speak from a program that pumps an `App` rather than waiting on a channel as above.

Utterances queue; `Pause`, `Resume` and `Cancel` control them, and `Voices` lists what the service offers. `Capabilities` says whether word boundaries, pause, pitch and volume work. `WithSilentOutput` synthesizes without sound, for tests.

| System | Service |
|---|---|
| Linux | Speech Dispatcher |
| Windows | SAPI 5 |
| macOS | AVSpeechSynthesizer |
| Browser | none |

With no service each utterance ends with `speech.SynthesisUnavailable`.

The library has no speech recognition.
