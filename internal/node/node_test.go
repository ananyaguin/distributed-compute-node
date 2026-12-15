package node

import (
	"path/filepath"
	"reflect"
	"testing"

	"dcn/internal/api"
)

func TestExpandKeepsValuesAsOneArgument(t *testing.T) {
	it := api.Item{ID: "x", Value: "a b; rm -rf / {out}", Files: []api.File{{Name: "scan 1.jpg"}}}
	got := Expand([]string{"tool", "--v={item}", "{file}", "{out}/{name}.txt"}, it, "/t", false, "linux")
	want := []string{"tool", "--v=a b; rm -rf / {out}", filepath.Join("/t", "scan 1.jpg"), filepath.Join("/t", "out") + "/scan 1.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestExpandQuotesForTheShell(t *testing.T) {
	it := api.Item{ID: "x", Value: "it's; echo pwned"}
	got := Expand([]string{"echo {item} | wc -c"}, it, "/t", true, "linux")
	if got[0] != "sh" || got[2] != `echo 'it'\''s; echo pwned' | wc -c` {
		t.Fatalf("got %q", got)
	}
	win := Expand([]string{"echo {item}"}, api.Item{Value: `say "hi"`}, `C:\t`, true, "windows")
	if win[0] != "cmd" || win[2] != `echo "say ""hi"""` {
		t.Fatalf("windows %q", win)
	}
}

func TestExpandFirstAndLastOfAChunk(t *testing.T) {
	got := Expand([]string{"-s", "{first}", "-e", "{last}"}, api.Item{Value: "11-20"}, "/t", false, "linux")
	if !reflect.DeepEqual(got, []string{"-s", "11", "-e", "20"}) {
		t.Fatalf("%q", got)
	}
	one := Expand([]string{"{first}-{last}"}, api.Item{Value: "7"}, "/t", false, "linux")
	if one[0] != "7-7" {
		t.Fatal(one)
	}
}

func TestOnlyGPUAndAIPictureTasksSeeTheGPU(t *testing.T) {
	hide := []string{"CUDA_VISIBLE_DEVICES="}
	if got := gpuEnv(api.Assignment{}); !reflect.DeepEqual(got, hide) {
		t.Fatalf("cpu task: %q", got)
	}
	if got := gpuEnv(api.Assignment{Needs: api.Needs{GPU: true}}); got != nil {
		t.Fatalf("gpu task: %q", got)
	}
	// AI pictures use the GPU when there is one and the CPU otherwise; imagine.py queues for the GPU itself
	if got := gpuEnv(api.Assignment{Needs: api.Needs{Tools: []string{"imagegen"}}}); got != nil {
		t.Fatalf("imagegen task: %q", got)
	}
}
