// Package capture streams the screen: a frame each time its pixels change,
// with the rectangles that changed. The cursor is never captured.
package capture

import (
	"image"
	"time"
)

// Frame is one captured screen image, Width pixels wide, scaled from the main
// display. Dirty are the rectangles that changed since the previous frame.
type Frame struct {
	At    time.Time
	Img   *image.RGBA
	Dirty []image.Rectangle
}

var onFrame func(Frame)

// toRGBA copies a BGRA buffer.
func toRGBA(bgra []byte, w, h, stride int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		src, dst := bgra[y*stride:y*stride+w*4], img.Pix[y*img.Stride:y*img.Stride+w*4]
		for x := 0; x < w*4; x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 255
		}
	}
	return img
}
