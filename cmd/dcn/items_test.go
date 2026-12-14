package main

import (
	"reflect"
	"testing"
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
