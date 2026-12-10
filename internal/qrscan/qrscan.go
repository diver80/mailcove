// Package qrscan reads a QR code from a photo, as a phone's camera takes it.
package qrscan

import (
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // camera photos
	_ "image/png"
	"os"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"golang.org/x/image/draw"
)

// ErrNoCode says the photo shows no readable QR code.
var ErrNoCode = errors.New("no QR code found")

// sides are the longer sides, in pixels, the photo is decoded at, in turn. A phone's photo of a
// code on a monitor is soft and carries the screen's pixel grid: at full size the binarizer
// trips over that noise, while scaled down it averages out and the modules stay clear. Smaller
// sizes come first as they decode fastest; the full photo is tried last.
var sides = []int{800, 1200, 600, 1600, 400}

// DecodeFile returns the text of the QR code in the image at path.
func DecodeFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return "", fmt.Errorf("read photo: %w", err)
	}
	return Decode(img)
}

// Decode returns the text of the QR code in img, trying several sizes and both of zxing's
// binarizers until one reads it.
func Decode(img image.Image) (string, error) {
	var tries []image.Image
	seen := map[image.Rectangle]bool{}
	for _, side := range append(sides, 0) {
		im := img
		if side > 0 {
			im = shrink(img, side)
		}
		if b := im.Bounds(); !seen[b] {
			seen[b] = true
			tries = append(tries, im)
		}
	}
	hints := map[gozxing.DecodeHintType]any{gozxing.DecodeHintType_TRY_HARDER: true}
	for _, im := range tries {
		src := gozxing.NewLuminanceSourceFromImage(im)
		for _, bin := range []gozxing.Binarizer{gozxing.NewHybridBinarizer(src), gozxing.NewGlobalHistgramBinarizer(src)} {
			bmp, err := gozxing.NewBinaryBitmap(bin)
			if err != nil {
				continue
			}
			res, err := qrcode.NewQRCodeReader().Decode(bmp, hints)
			if err == nil && res.GetText() != "" {
				return res.GetText(), nil
			}
		}
	}
	return "", ErrNoCode
}

func shrink(img image.Image, side int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= side && h <= side {
		return img
	}
	if w >= h {
		h, w = h*side/w, side
	} else {
		w, h = w*side/h, side
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}
