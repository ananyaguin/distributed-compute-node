package main

import "testing"

func TestParseMB(t *testing.T) {
	for in, want := range map[string]int{"512M": 512, "2G": 2048, "1.5g": 1536, "300": 300} {
		if got, err := parseMB(in); err != nil || got != want {
			t.Errorf("parseMB(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := parseMB("lots"); err == nil {
		t.Error("parseMB accepted lots")
	}
}
