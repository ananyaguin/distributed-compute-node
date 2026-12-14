package main

import (
	"reflect"
	"testing"

	"dcn/internal/api"
)

func ids(its []pending) []string {
	var out []string
	for _, it := range its {
		out = append(out, it.ID+"="+it.Value)
	}
	return out
}

func TestRangeItems(t *testing.T) {
	its, err := items(nil, "1-3", nil)
	if err != nil || !reflect.DeepEqual(ids(its), []string{"1=1", "2=2", "3=3"}) {
		t.Fatalf("%v %v", ids(its), err)
	}
	for _, bad := range []string{"3-1", "a-b", "1-200000", "5"} {
		if _, err := items(nil, bad, nil); err == nil {
			t.Errorf("range %q accepted", bad)
		}
	}
}

func TestValueItemsGetSafeUniqueIDs(t *testing.T) {
	its, _ := items(nil, "", []string{"0.1", "a/b", "0.1", ".hidden"})
	if got := ids(its); !reflect.DeepEqual(got, []string{"0.1=0.1", "2=a/b", "3=0.1", "4=.hidden"}) {
		t.Fatalf("%v", got)
	}
}

func TestFileItemsUseBaseNames(t *testing.T) {
	its, _ := items([]string{"/x/scan.jpg", "/y/scan.jpg", "/x/p 2.png"}, "", nil)
	if got := ids(its); !reflect.DeepEqual(got, []string{"scan.jpg=scan.jpg", "2=scan.jpg", "p 2.png=p 2.png"}) {
		t.Fatalf("%v", got)
	}
	if its[1].Path != "/y/scan.jpg" {
		t.Fatal(its[1].Path)
	}
}

func TestNoItemSourceIsAnError(t *testing.T) {
	if _, err := items(nil, "", nil); err == nil {
		t.Fatal("empty job accepted")
	}
}

func TestRangeChunks(t *testing.T) {
	its, err := chunked(nil, "1-25", nil, 10)
	if err != nil || !reflect.DeepEqual(ids(its), []string{"1-10=1-10", "11-20=11-20", "21-25=21-25"}) {
		t.Fatalf("%v %v", ids(its), err)
	}
}

func TestFilesInNaturalOrder(t *testing.T) {
	got := naturalSort([]string{"p10.png", "p2.png", "p1.png", "a.png"})
	if !reflect.DeepEqual(got, []string{"a.png", "p1.png", "p2.png", "p10.png"}) {
		t.Fatal(got)
	}
}

func TestMissingCapability(t *testing.T) {
	nodes := []api.NodeView{{State: "online", Info: api.NodeInfo{Tools: map[string]string{"ffmpeg": "8"}}}}
	if got := missing(api.Needs{Tools: []string{"blender"}}, nodes); got != "blender" {
		t.Fatalf("got %q", got)
	}
	if got := missing(api.Needs{Tools: []string{"ffmpeg"}, GPU: true}, nodes); got != "a GPU" {
		t.Fatalf("got %q", got)
	}
	if got := missing(api.Needs{Tools: []string{"ffmpeg"}}, nodes); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMissingRoomForCPUsAndMemory(t *testing.T) {
	nodes := []api.NodeView{{State: "online", Info: api.NodeInfo{Cores: 16, CPUShare: 75, MemMB: 16000}}}
	if got := missing(api.Needs{CPUs: 16}, nodes); got != "16 offered CPU cores" {
		t.Fatalf("got %q", got)
	}
	if got := missing(api.Needs{MemMB: 15000}, nodes); got != "15000 MB of free memory" {
		t.Fatalf("got %q", got)
	}
	if got := missing(api.Needs{CPUs: 12, MemMB: 12000}, nodes); got != "" {
		t.Fatalf("got %q", got)
	}
}
