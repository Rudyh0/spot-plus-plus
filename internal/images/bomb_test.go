package images

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

// A small file that unpacks to a huge image is refused before decoding.
func TestImageBombRefused(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 6300, 6300)) // 39.7 MP in ~51 KB
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	if _, _, err := Process(b.Bytes()); err == nil {
		t.Fatalf("a %d KB file of 39.7 MP was processed", b.Len()/1024)
	}
	ok := image.NewGray(image.Rect(0, 0, 4000, 3000)) // 12 MP: a large photo
	b.Reset()
	_ = png.Encode(&b, ok)
	if _, _, err := Process(b.Bytes()); err != nil {
		t.Fatalf("12 MP refused: %v", err)
	}
}
