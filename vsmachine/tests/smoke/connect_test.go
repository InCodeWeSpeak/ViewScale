package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
)

func jpegOf(t *testing.T, img image.Image) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 40}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func filled(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

// Black and one flat colour are no picture; a dark wallpaper under a lit bar
// is one.
func TestBlankPicture(t *testing.T) {
	desktop := filled(640, 400, color.RGBA{12, 14, 20, 255})
	draw.Draw(desktop, image.Rect(0, 0, 640, 24), image.NewUniform(color.RGBA{230, 230, 230, 255}), image.Point{}, draw.Src)
	for _, tc := range []struct {
		name  string
		img   image.Image
		blank bool
	}{
		{"black", filled(640, 400, color.Black), true},
		{"grey", filled(640, 400, color.RGBA{90, 90, 90, 255}), true},
		{"a dark desktop", desktop, false},
	} {
		screen, err := drawPicture(nil, jpegOf(t, tc.img))
		if err != nil {
			t.Fatal(err)
		}
		lit, spread := lightness(screen)
		if blank := lit < 0.005 || spread < 2; blank != tc.blank {
			t.Errorf("%s: blank %v (%.3f lit, spread %.1f)", tc.name, blank, lit, spread)
		}
	}
}

// Tiles are drawn where they say, over the picture before.
func TestDrawTiles(t *testing.T) {
	screen, err := drawPicture(nil, jpegOf(t, filled(128, 128, color.Black)))
	if err != nil {
		t.Fatal(err)
	}
	tile := jpegOf(t, filled(64, 64, color.White))
	body := []byte("VST1")
	body = binary.BigEndian.AppendUint16(body, 128)
	body = binary.BigEndian.AppendUint16(body, 128)
	body = binary.BigEndian.AppendUint16(body, 1)
	for _, v := range []uint16{64, 64, 64, 64} {
		body = binary.BigEndian.AppendUint16(body, v)
	}
	body = binary.BigEndian.AppendUint32(body, uint32(len(tile)))
	body = append(body, tile...)
	if screen, err = drawPicture(screen, body); err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := screen.At(100, 100).RGBA(); r>>8 < 200 {
		t.Errorf("the tile was not drawn at 64,64: %d", r>>8)
	}
	if r, _, _, _ := screen.At(10, 10).RGBA(); r>>8 > 50 {
		t.Errorf("the picture before was not kept: %d", r>>8)
	}
}
