package appicon

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

func TestPNGHasTheAskedSize(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(PNG(64)))
	if err != nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("%v %v", err, img)
	}
}

func TestICOListsItsImages(t *testing.T) {
	b := ICO()
	if binary.LittleEndian.Uint16(b[2:]) != 1 || binary.LittleEndian.Uint16(b[4:]) != 4 {
		t.Fatalf("header % x", b[:6])
	}
}

func TestICNSLengthMatches(t *testing.T) {
	b := ICNS()
	if string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:])) != len(b) {
		t.Fatalf("header % x len %d", b[:8], len(b))
	}
}
