package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dcn/internal/hub"
)

func TestImagineSplitsSeedsIntoTasks(t *testing.T) {
	sp := imagineSpec("a fox made of fire", 10)
	if !slices.Equal(sp.Needs.Tools, []string{"imagegen"}) || sp.Argv[1] != "compute" || sp.Argv[2] != "imagine" || sp.Argv[3] != "a fox made of fire" {
		t.Fatalf("spec: %+v", sp)
	}
	var vals []string
	for _, it := range sp.Items {
		vals = append(vals, it.Value)
	}
	if !slices.Equal(vals, []string{"0-3", "4-7", "8-9"}) {
		t.Fatalf("seeds: %v", vals)
	}
	if hub.ForBrowser(sp) {
		t.Fatal("phones cannot make AI images")
	}
}

func TestImagegenIsAToolOnceSetUp(t *testing.T) {
	t.Setenv("DCN_HOME", t.TempDir())
	if _, ok := imagegenTool(); ok {
		t.Fatal("found before setup")
	}
	os.MkdirAll(imagineDir(), 0o755)
	os.WriteFile(filepath.Join(imagineDir(), "ready"), []byte("sd-turbo\n"), 0o644)
	if tl, ok := imagegenTool(); !ok || tl.Name != "imagegen" {
		t.Fatalf("after setup: %+v %v", tl, ok)
	}
}
