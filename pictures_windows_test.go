package oneplatform_test

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"recursiveai.org/go/oneplatform/capture"
)

func imageRect(x, y, w, h int) image.Rectangle { return image.Rect(x, y, x+w, y+h) }

// savePicture writes a capture into the folder ONEPLATFORM_TEST_PICTURES names,
// for a person to look at.
func savePicture(t *testing.T, name string, img *capture.Image) {
	dir := os.Getenv("ONEPLATFORM_TEST_PICTURES")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Error(err)
		return
	}
	defer f.Close()
	if err := img.WritePNG(f); err != nil {
		t.Error(err)
	}
}
