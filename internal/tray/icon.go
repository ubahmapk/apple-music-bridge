package tray

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// icon draws a single-colour template image, which macOS tints for light and
// dark menu bars. A problem changes the shape, since colour is not available.
func icon(problem bool) []byte {
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	black := color.NRGBA{A: 255}
	rect := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetNRGBA(x, y, black)
			}
		}
	}
	disc := func(cx, cy, r int) {
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				if (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r {
					img.SetNRGBA(x, y, black)
				}
			}
		}
	}
	if problem { // an exclamation mark
		rect(15, 4, 21, 23)
		disc(18, 30, 4)
	} else { // a pair of beamed notes
		disc(10, 27, 5)
		disc(27, 24, 5)
		rect(12, 8, 15, 27)
		rect(29, 5, 32, 24)
		rect(12, 5, 32, 11)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img) // an in-memory image cannot fail to encode
	return b.Bytes()
}
