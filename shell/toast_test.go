package shell

import (
	"encoding/xml"
	"testing"
)

// A title, body or label cannot add markup to the toast.
func TestToastXMLEscapes(t *testing.T) {
	doc := toastXML(Notification{ID: "n", Title: `a<b>&"c"`, Body: "</text><text>x", Actions: []NotificationAction{{ID: `i"d`, Label: `"/><x`}}})
	var got struct {
		Text    []string `xml:"visual>binding>text"`
		Actions []struct {
			Content   string `xml:"content,attr"`
			Arguments string `xml:"arguments,attr"`
		} `xml:"actions>action"`
	}
	if err := xml.Unmarshal([]byte(doc), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Text) != 2 || got.Text[0] != `a<b>&"c"` || got.Text[1] != "</text><text>x" {
		t.Errorf("texts %q", got.Text)
	}
	if len(got.Actions) != 1 || got.Actions[0].Content != `"/><x` || got.Actions[0].Arguments != toastArguments("n", `i"d`) {
		t.Errorf("actions %+v", got.Actions)
	}
}

func TestParseToastActivation(t *testing.T) {
	want := ToastActivation{ID: "a b&c", Action: "x=y"}
	if got, ok := ParseToastActivation([]string{"--flag", toastArguments(want.ID, want.Action)}); !ok || got != want {
		t.Errorf("got %+v, %v", got, ok)
	}
	for _, args := range [][]string{nil, {""}, {"button0"}, {"--open", "notes.txt"}, {toastPrefix + "%zz"}, {toastPrefix}} {
		if got, ok := ParseToastActivation(args); ok {
			t.Errorf("%q: %+v", args, got)
		}
	}
}

func FuzzParseToastActivation(f *testing.F) {
	f.Add(toastArguments("id", "action"))
	f.Fuzz(func(t *testing.T, s string) {
		if a, ok := ParseToastActivation([]string{s}); ok && len(a.ID)+len(a.Action) > maxToastArguments {
			t.Errorf("%d bytes", len(a.ID)+len(a.Action))
		}
	})
}
