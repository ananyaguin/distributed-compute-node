package node

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dcn/internal/api"
	"dcn/internal/client"
	"dcn/internal/sandbox"
)

// A finished task stays in the poll's list until its result is accepted, so a hub that hears a poll
// before the delayed report does not give the task to another machine.
func TestFinishedTaskHeldUntilReported(t *testing.T) {
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case arrived <- struct{}{}:
		default:
		}
		<-release
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	w := &worker{
		cfg:  Config{Dir: t.TempDir(), RetryEvery: time.Millisecond, Logf: t.Logf, Exec: func(context.Context, sandbox.Spec) (int, error) { return 1, nil }},
		c:    client.New([]string{srv.URL}, "", "n.x.y"),
		runs: map[string]*running{},
	}
	w.start(context.Background(), api.Assignment{TaskID: "j1.0", Attempt: 1, Argv: []string{"true"}})
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("report never sent")
	}
	if h := w.held(); len(h) != 1 || h[0].TaskID != "j1.0" {
		t.Fatalf("held while reporting: %+v", h)
	}
	close(release)
	w.wg.Wait()
	if h := w.held(); len(h) != 0 {
		t.Fatalf("held after report: %+v", h)
	}
}
