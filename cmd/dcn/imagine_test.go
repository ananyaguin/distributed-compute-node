package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

func TestImagineRunsInsideTheVenv(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	dir := t.TempDir()
	if out, err := exec.Command(py, "-m", "venv", "--without-pip", filepath.Join(dir, "venv")).CombinedOutput(); err != nil {
		t.Fatalf("venv: %v %s", err, out)
	}
	cmd := &exec.Cmd{Path: venvPython(dir), Args: pythonArgv(dir, "-c", "import sys; print(sys.prefix)")}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != filepath.Join(dir, "venv") {
		t.Fatalf("python ran outside the venv: %s", got)
	}
}
