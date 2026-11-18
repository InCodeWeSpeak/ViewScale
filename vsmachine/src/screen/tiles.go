package screen

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
)

// The grid the viewer decodes: 64 px squares of the scaled picture, each its
// own JPEG.
const TileSide = 64

const TilesMagic = "VST1"

func grid(w, h int) []image.Rectangle {
	out := make([]image.Rectangle, 0, ((w+TileSide-1)/TileSide)*((h+TileSide-1)/TileSide))
	for y := 0; y < h; y += TileSide {
		for x := 0; x < w; x += TileSide {
			out = append(out, image.Rect(x, y, min(x+TileSide, w), min(y+TileSide, h)))
		}
	}
	return out
}

// EncodeFull is one JPEG of the whole picture, which the viewer recognises by
// the header not being VST1: everything marked, or more than half the tiles.
func EncodeFull(img *image.RGBA, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeTiles(img *image.RGBA, tiles []image.Rectangle, quality int) ([]byte, error) {
	size := img.Bounds().Size()
	out := make([]byte, 0, 10+len(tiles)*2048)
	out = append(out, TilesMagic...)
	out = binary.BigEndian.AppendUint16(out, uint16(size.X))
	out = binary.BigEndian.AppendUint16(out, uint16(size.Y))
	out = binary.BigEndian.AppendUint16(out, uint16(len(tiles)))
	var buf bytes.Buffer
	for _, t := range tiles {
		buf.Reset()
		if err := jpeg.Encode(&buf, img.SubImage(t), &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		out = binary.BigEndian.AppendUint16(out, uint16(t.Min.X))
		out = binary.BigEndian.AppendUint16(out, uint16(t.Min.Y))
		out = binary.BigEndian.AppendUint16(out, uint16(t.Dx()))
		out = binary.BigEndian.AppendUint16(out, uint16(t.Dy()))
		out = binary.BigEndian.AppendUint32(out, uint32(buf.Len()))
		out = append(out, buf.Bytes()...)
	}
	return out, nil
}
