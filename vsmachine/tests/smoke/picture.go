package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"math"
)

// drawPicture puts a picture on the screen as the page does: a whole JPEG is
// the screen, and VST1 tiles are drawn over the one before.
func drawPicture(screen *image.RGBA, body []byte) (*image.RGBA, error) {
	if !bytes.HasPrefix(body, []byte("VST1")) {
		whole, _, err := image.Decode(bytes.NewReader(body))
		if err != nil {
			return screen, fmt.Errorf("a picture did not decode: %v", err)
		}
		screen = image.NewRGBA(whole.Bounds())
		draw.Draw(screen, screen.Bounds(), whole, whole.Bounds().Min, draw.Src)
		return screen, nil
	}
	if len(body) < 10 {
		return screen, errors.New("a picture of tiles is cut short")
	}
	w, h := int(binary.BigEndian.Uint16(body[4:])), int(binary.BigEndian.Uint16(body[6:]))
	if screen == nil || screen.Bounds().Dx() != w || screen.Bounds().Dy() != h {
		screen = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	count := int(binary.BigEndian.Uint16(body[8:]))
	at := 10
	for range count {
		if at+12 > len(body) {
			return screen, errors.New("a picture of tiles is cut short")
		}
		x, y := int(binary.BigEndian.Uint16(body[at:])), int(binary.BigEndian.Uint16(body[at+2:]))
		size := int(binary.BigEndian.Uint32(body[at+8:]))
		at += 12
		if at+size > len(body) {
			return screen, errors.New("a picture of tiles is cut short")
		}
		tile, _, err := image.Decode(bytes.NewReader(body[at : at+size]))
		if err != nil {
			return screen, fmt.Errorf("a tile did not decode: %v", err)
		}
		at += size
		draw.Draw(screen, tile.Bounds().Sub(tile.Bounds().Min).Add(image.Pt(x, y)), tile, tile.Bounds().Min, draw.Src)
	}
	return screen, nil
}

// lightness is the share of pixels that are not dark, and how far the
// brightness spreads (its standard deviation, out of 255).
func lightness(img *image.RGBA) (lit, spread float64) {
	var n, bright int
	var sum, squares float64
	for i := 0; i+3 < len(img.Pix); i += 4 {
		y := (299*float64(img.Pix[i]) + 587*float64(img.Pix[i+1]) + 114*float64(img.Pix[i+2])) / 1000
		if y > 24 {
			bright++
		}
		sum += y
		squares += y * y
		n++
	}
	if n == 0 {
		return 0, 0
	}
	mean := sum / float64(n)
	return float64(bright) / float64(n), math.Sqrt(max(0, squares/float64(n)-mean*mean))
}

// blank is whether a screen is no picture: black, or one colour edge to edge.
// A dark wallpaper is still a picture, since its bar and icons are lit.
func blank(img *image.RGBA) bool {
	lit, spread := lightness(img)
	return lit < 0.005 || spread < 2
}
