package speech_test

import (
	"context"
	"log"

	"recursiveai.org/go/oneplatform"
	"recursiveai.org/go/oneplatform/event"
	"recursiveai.org/go/oneplatform/speech"
)

// Speak a sentence and close the window when it has been said. The handler runs
// on a goroutine of the synthesizer, so it hands its news to the window's
// goroutine with App.Post. This example is not run by tests: it is heard.
func ExampleSynth_Speak() {
	err := oneplatform.Run(func(app *oneplatform.App) error {
		win, err := app.NewWindow(oneplatform.WithTitle("Reading"))
		if err != nil {
			return err
		}
		synth := speech.New(func(e speech.Event) {
			app.Post(func() {
				switch e.Type {
				case speech.Boundary:
					log.Print("at character ", e.CharIndex)
				case speech.End:
					app.RequestQuit()
				case speech.Error:
					log.Print("not spoken: ", e.Code)
					app.RequestQuit()
				}
			})
		})
		defer synth.Close()
		synth.Speak(speech.Utterance{Text: "Your build is ready.", Lang: "en-US"})
		for ev := range app.Events(context.Background()) {
			switch ev.(type) {
			case event.CloseRequested, event.QuitRequested:
				return win.Close()
			}
		}
		return app.Err()
	})
	if err != nil {
		log.Fatal(err)
	}
}
