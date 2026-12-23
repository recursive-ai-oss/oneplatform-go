package oneplatform_test

import (
	"testing"

	"recursiveai.org/go/oneplatform"
)

func TestClipboardSetDataNamesAndPictures(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	c := app.Clipboard()
	for _, name := range []string{"nope", "a/b c", ""} {
		if c.SetData(map[string][]byte{name: {1}}) == nil {
			t.Errorf("SetData accepted the name %q", name)
		}
	}
	if c.SetData(map[string][]byte{"image/png": {0, 1}}) == nil {
		t.Error("SetData accepted bytes that are no PNG")
	}
	items := map[string][]byte{oneplatform.MIMEText: []byte("t"), "image/png": {0, 1}}
	if err := c.SetData(items); err != nil {
		t.Fatal(err)
	}
	text, _ := c.Text()
	if png, _ := c.Data("image/png"); text != "t" || png != nil {
		t.Errorf("text %q, picture %v", text, png)
	}
	if len(items) != 2 {
		t.Error("SetData changed the caller's map")
	}
}
