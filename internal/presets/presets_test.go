package presets

import (
	"reflect"
	"strings"
	"testing"

	"dcn/internal/api"
)

func apply(t *testing.T, name string, o Options) api.JobSpec {
	t.Helper()
	var sp api.JobSpec
	if err := Apply(name, o, &sp); err != nil {
		t.Fatal(err)
	}
	return sp
}

func TestRenderFramesInChunks(t *testing.T) {
	sp := apply(t, "render", Options{Input: "scene.blend"})
	want := []string{"blender", "-b", "{dir}/scene.blend", "-o", "{out}/frame_#####", "-F", "PNG", "-s", "{first}", "-e", "{last}", "-a"}
	if !reflect.DeepEqual(sp.Argv, want) || sp.Needs.GPU || !reflect.DeepEqual(sp.Needs.Tools, []string{"blender"}) || sp.Preset != "render" {
		t.Fatalf("%q %+v", sp.Argv, sp.Needs)
	}
	g := apply(t, "render", Options{Input: "scene.blend", GPU: true})
	if !g.Needs.GPU || strings.Join(g.Argv[len(g.Argv)-3:], " ") != "-- --cycles-device CUDA" {
		t.Fatalf("gpu %q", g.Argv)
	}
}

func TestVideoUsesNVENCOnlyWithGPU(t *testing.T) {
	sp := apply(t, "video", Options{})
	if !strings.Contains(strings.Join(sp.Argv, " "), "-i {file} -c:v libx264") || sp.Argv[len(sp.Argv)-1] != "{out}/{name}.mp4" {
		t.Fatalf("%q", sp.Argv)
	}
	g := apply(t, "video", Options{GPU: true})
	if !strings.Contains(strings.Join(g.Argv, " "), "-c:v h264_nvenc") || !g.Needs.GPU {
		t.Fatalf("%q", g.Argv)
	}
	c := apply(t, "video", Options{Args: "-vf scale=-2:720 -c:v libx265"})
	if !strings.Contains(strings.Join(c.Argv, " "), "-i {file} -vf scale=-2:720 -c:v libx265 {out}/{name}.mp4") {
		t.Fatalf("%q", c.Argv)
	}
}

func TestSweepRunsTheScriptPerValue(t *testing.T) {
	sp := apply(t, "sweep", Options{Input: "train.py", GPU: true})
	if !reflect.DeepEqual(sp.Argv, []string{"python3", "{dir}/train.py", "{item}", "{out}"}) || !sp.Needs.GPU {
		t.Fatalf("%q", sp.Argv)
	}
}

func TestOCRMergesText(t *testing.T) {
	sp := apply(t, "ocr", Options{Lang: "eng+hin"})
	if !reflect.DeepEqual(sp.Argv, []string{"tesseract", "{file}", "{out}/{name}", "-l", "eng+hin"}) || sp.Merge != "text" {
		t.Fatalf("%q %q", sp.Argv, sp.Merge)
	}
}

func TestPresetsNeedTheirInput(t *testing.T) {
	var sp api.JobSpec
	for _, name := range []string{"render", "sweep"} {
		if err := Apply(name, Options{}, &sp); err == nil {
			t.Errorf("%s without a file accepted", name)
		}
	}
	if err := Apply("nope", Options{}, &sp); err == nil {
		t.Error("unknown preset accepted")
	}
}
