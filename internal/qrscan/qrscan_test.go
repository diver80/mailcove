package qrscan

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	qr "github.com/skip2/go-qrcode"
)

// A QR code as the desktop shows it, photographed small inside a large, grey photo.
func TestDecodeCodeInsideLargePhoto(t *testing.T) {
	want := "mailcove-pair://v1?h=192.168.1.20:41234&k=abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"
	code, err := qr.New(want, qr.Medium)
	if err != nil {
		t.Fatal(err)
	}
	small := code.Image(420)
	photo := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	draw.Draw(photo, photo.Bounds(), &image.Uniform{color.RGBA{180, 180, 175, 255}}, image.Point{}, draw.Src)
	draw.Draw(photo, image.Rect(1500, 1100, 1920, 1520), small, image.Point{}, draw.Src)
	got, err := Decode(photo)
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Decode(image.NewRGBA(image.Rect(0, 0, 300, 300))); err != ErrNoCode {
		t.Fatalf("empty photo: %v", err)
	}
}

// A phone's photo of the code on a monitor: large, with the screen's dark pixel grid running
// through every module. At full size the binarizer reads the grid as structure and finds no
// code; the size ladder decodes it.
func TestDecodePhotoOfScreen(t *testing.T) {
	want := "mailcove-pair://v1?k=" + strings.Repeat("A", 43) + "&t=" + strings.Repeat("b", 22) + "&url=http%3A%2F%2F192.168.1.20%3A41234%2Ftransfer"
	code, err := qr.New(want, qr.Medium)
	if err != nil {
		t.Fatal(err)
	}
	src := code.Image(400)
	const size, grid, margin = 2000, 4, 200
	photo := image.NewGray(image.Rect(0, 0, size+2*margin, size+2*margin))
	for i := range photo.Pix {
		photo.Pix[i] = 60 // the dark window around the code
	}
	b := src.Bounds()
	for y := range size {
		for x := range size {
			v := int(color.GrayModel.Convert(src.At(b.Min.X+x*b.Dx()/size, b.Min.Y+y*b.Dy()/size)).(color.Gray).Y)*7/10 + 40
			if x%grid == 0 || y%grid == 0 {
				v = v * 45 / 100 // the gap between the screen's pixels
			}
			photo.SetGray(x+margin, y+margin, color.Gray{uint8(v)})
		}
	}
	got, err := Decode(photo)
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}
