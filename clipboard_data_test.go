package oneplatform_test

import (
	"errors"
	"testing"

	"recursiveai.org/go/oneplatform"
)

func TestClipboardData(t *testing.T) {
	app, err := oneplatform.New(oneplatform.WithBackend(oneplatform.BackendHeadless))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	c := app.Clipboard()
	if err := c.SetData(map[string][]byte{"text/plain;charset=utf-8": []byte("t"), "image/png": []byte("\x89PNG\r\n\x1a\n")}); err != nil {
		t.Fatal(err)
	}
	if b, err := c.Data("image/png"); err != nil || len(b) != 8 {
		t.Fatalf("Data = %v, %v", b, err)
	}
	if s, _ := c.Text(); s != "t" {
		t.Fatalf("Text = %q", s)
	}
	if b, err := c.Data(oneplatform.MIMEText); err != nil || string(b) != "t" {
		t.Fatalf("text data = %q, %v", b, err)
	}
	if err := c.SetData(map[string][]byte{oneplatform.MIMEText: {1}, "text/plain;charset=UTF-8": {2}}); !errors.Is(err, oneplatform.ErrClipboardContent) {
		t.Fatalf("two names for text: %v", err)
	}
	if err := c.SetData(map[string][]byte{"a/b": make([]byte, oneplatform.MaxClipboardData+1)}); !errors.Is(err, oneplatform.ErrClipboardTooLarge) {
		t.Fatal("over the limit:", err)
	}
}
