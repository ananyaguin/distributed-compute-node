// Package appicon draws dcn's icon (three linked machines on a blue tile) in code, for the tray and
// the installers, so the repository holds no image files.
package appicon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

var (
	tile = color.NRGBA{0x1f, 0x6f, 0xeb, 0xff}
	dots = [3][2]float64{{0.5, 0.28}, {0.27, 0.7}, {0.73, 0.7}}
)

// cover says how much of the pixel at (x, y) in a unit square is ink: 0 background, 1 tile, 2 white.
func cover(x, y float64) int {
	for _, d := range dots {
		if math.Hypot(x-d[0], y-d[1]) < 0.1 {
			return 2
		}
	}
	for i := range dots {
		a, b := dots[i], dots[(i+1)%3]
		if segDist(x, y, a, b) < 0.022 {
			return 2
		}
	}
	// rounded square, corner radius 0.2
	cx, cy := math.Max(math.Abs(x-0.5)-0.3, 0), math.Max(math.Abs(y-0.5)-0.3, 0)
	if math.Hypot(cx, cy) <= 0.2 {
		return 1
	}
	return 0
}

func segDist(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := math.Max(0, math.Min(1, ((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-a[0]-t*dx, y-a[1]-t*dy)
}

// PNG draws the icon at size×size, smoothed with 4×4 samples a pixel.
func PNG(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const n = 4
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, g, b, a float64
			for sy := 0; sy < n; sy++ {
				for sx := 0; sx < n; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/n) / float64(size)
					y := (float64(py) + (float64(sy)+0.5)/n) / float64(size)
					switch cover(x, y) {
					case 1:
						r, g, b, a = r+float64(tile.R), g+float64(tile.G), b+float64(tile.B), a+255
					case 2:
						r, g, b, a = r+255, g+255, b+255, a+255
					}
				}
			}
			if a > 0 { // un-premultiply the average
				img.SetNRGBA(px, py, color.NRGBA{uint8(r * 255 / a), uint8(g * 255 / a), uint8(b * 255 / a), uint8(a / (n * n))})
			}
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// ICO is a Windows icon holding PNG images at 16, 32, 48 and 256 pixels.
func ICO() []byte {
	sizes := []int{16, 32, 48, 256}
	var head, body bytes.Buffer
	binary.Write(&head, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, s := range sizes {
		p := PNG(s)
		dim := uint8(s % 256) // 0 means 256
		binary.Write(&head, binary.LittleEndian, struct {
			W, H, Colors, Reserved uint8
			Planes, Bits           uint16
			Size, Offset           uint32
		}{dim, dim, 0, 0, 1, 32, uint32(len(p)), uint32(offset + body.Len())})
		body.Write(p)
	}
	return append(head.Bytes(), body.Bytes()...)
}

// ICNS is a macOS icon holding PNG images at 128, 256, 512 and 1024 pixels.
func ICNS() []byte {
	var body bytes.Buffer
	for _, e := range []struct {
		kind string
		size int
	}{{"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}} {
		p := PNG(e.size)
		body.WriteString(e.kind)
		binary.Write(&body, binary.BigEndian, uint32(8+len(p)))
		body.Write(p)
	}
	out := []byte("icns")
	out = binary.BigEndian.AppendUint32(out, uint32(8+body.Len()))
	return append(out, body.Bytes()...)
}
