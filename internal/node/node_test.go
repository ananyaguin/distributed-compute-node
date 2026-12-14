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
