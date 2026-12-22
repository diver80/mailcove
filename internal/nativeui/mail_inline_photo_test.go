package nativeui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	c := color.NRGBA{R: 200, G: 30, B: 30, A: 255}
	for y := 0; y < h; y += 97 {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A 24 MP phone photo embedded via cid: used to be rejected by the 16 MP safety limit and
// showed only its "[image]" placeholder. It must now decode, shrunk for display.
func TestDecodeReaderImageShrinksLargePhoto(t *testing.T) {
	data := encodeTestPNG(t, 5712, 4284)
	src, err := decodeReaderImage(data, maxEmbeddedImageBytes)
	if err != nil {
		t.Fatalf("large embedded photo must decode, got %v", err)
	}
	b, ok := src.(*ui.Bitmap)
	if !ok {
		t.Fatalf("want *ui.Bitmap, got %T", src)
	}
	w, h := b.Size()
	if w != readerImageMaxSide || h <= 0 || h >= w {
		t.Fatalf("want shrunk to %d px wide keeping aspect, got %dx%d", readerImageMaxSide, w, h)
	}
}

func TestDecodeReaderImageKeepsSmallAndRejectsUnsafe(t *testing.T) {
	src, err := decodeReaderImage(encodeTestPNG(t, 640, 480), maxEmbeddedImageBytes)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := src.(*ui.Bitmap).Size(); w != 640 || h != 480 {
		t.Fatalf("small image must keep its size, got %dx%d", w, h)
	}
	if _, err := decodeReaderImage([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), maxEmbeddedImageBytes); err == nil {
		t.Fatal("svg must be rejected")
	}
	// Oversized canvas (wider than maxReaderDecodeSide) is rejected before decoding.
	bomb := encodeTestPNG(t, maxReaderDecodeSide+1, 1)
	if _, err := decodeReaderImage(bomb, maxEmbeddedImageBytes); err == nil || !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("pixel bomb must be rejected, got %v", err)
	}
	// Remote images keep their stricter byte limit.
	big := make([]byte, maxRemoteImageBytes+1)
	if _, err := decodeReaderImage(big, maxRemoteImageBytes); err == nil {
		t.Fatal("remote image above limit must be rejected")
	}
}

func TestWebPDecoderRegistered(t *testing.T) {
	// Minimal lossless 1x1 WebP.
	webp := []byte{
		0x52, 0x49, 0x46, 0x46, 0x1a, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50,
		0x56, 0x50, 0x38, 0x4c, 0x0d, 0x00, 0x00, 0x00, 0x2f, 0x00, 0x00, 0x00,
		0x10, 0x07, 0x10, 0x11, 0x11, 0x88, 0x88, 0xfe, 0x07, 0x00,
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(webp)); err != nil || format != "webp" {
		t.Fatalf("webp decoder must be registered, got format=%q err=%v", format, err)
	}
}
