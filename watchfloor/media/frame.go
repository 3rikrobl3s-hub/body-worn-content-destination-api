// Package media draws headquarters-side preview frames.
// Simulated tiles never open a camera connection.
package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
)

// JPEG returns a small preview. wide is the inspect frame; otherwise it is a wall tile.
func JPEG(label string, hue, tick int, wide bool) []byte {
	w, h := 320, 180
	if wide {
		w, h = 960, 540
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r, g, b := hueColor(hue + len(label))
	bg := color.RGBA{R: r, G: g, B: b, A: 255}
	bar := color.RGBA{R: 232, G: 236, B: 232, A: 255}
	x := 0
	if w > 0 {
		x = (tick*17 + len(label)*13) % w
	}
	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			img.SetRGBA(px, py, bg)
		}
	}
	bw := w / 18
	if bw < 4 {
		bw = 4
	}
	for py := 0; py < h; py++ {
		for px := x; px < x+bw && px < w; px++ {
			img.SetRGBA(px, py, bar)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 45})
	return buf.Bytes()
}

func hueColor(hue int) (uint8, uint8, uint8) {
	if hue < 0 {
		hue = -hue
	}
	switch hue % 6 {
	case 0:
		return 28, 48, 64
	case 1:
		return 48, 42, 36
	case 2:
		return 32, 52, 44
	case 3:
		return 52, 36, 40
	case 4:
		return 36, 40, 58
	default:
		return 42, 48, 34
	}
}
