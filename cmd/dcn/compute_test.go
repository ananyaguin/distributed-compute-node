package main

import (
	"bytes"
	"testing"
)

func TestFractalStripsCoverThePicture(t *testing.T) {
	f := fractal{W: 40, H: 30, Strips: 7, Iter: 50, SS: 1}
	rows := 0
	for s := range f.Strips {
		y0, n := f.rows(s)
		if y0 != rows {
			t.Fatalf("strip %d starts at row %d, want %d", s, y0, rows)
		}
		if got := len(f.strip(s)); got != f.W*n*3 {
			t.Fatalf("strip %d has %d bytes, want %d", s, got, f.W*n*3)
		}
		rows += n
	}
	if rows != f.H {
		t.Fatalf("strips cover %d rows of %d", rows, f.H)
	}
	if !bytes.Equal(f.strip(3), f.strip(3)) {
		t.Fatal("the same strip differs between runs: machines would not agree")
	}
}
