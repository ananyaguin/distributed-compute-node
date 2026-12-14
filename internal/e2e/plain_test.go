package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"dcn/internal/api"
	"dcn/internal/client"
	"dcn/internal/hub"
	"dcn/internal/tunnel"
)

// A hosted hub (Render) speaks plain HTTP behind the host's HTTPS proxy and has no pinned certificate.
func startPlainHub(t *testing.T) *hubProc {
	t.Helper()
	srv, err := hub.NewServer(hub.Config{Dir: t.TempDir(), Secret: secret, Lease: 2 * time.Second, PollWait: 300 * time.Millisecond, TickEvery: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	go srv.Run(ctx)
	ts := httptest.NewServer(srv.Handler())
	h := &hubProc{url: ts.URL, srv: srv, hs: &http.Server{}, stop: func() { stop(); ts.Close() }}
	t.Cleanup(h.close)
	return h
}

func TestPlainHubRunsJobsAndRelaysApps(t *testing.T) {
	h := startPlainHub(t)
	startNode(t, h, "a")
	c := admin(h)
	id, err := c.Submit(helperJob("x", "y"))
	if err != nil {
		t.Fatal(err)
	}
	if v := waitJob(t, c, id, 20*time.Second); v.Counts["done"] != 2 {
		t.Fatalf("%+v", v.Counts)
	}
	var stopped atomic.Int32
	appWorker(t, h, &stopped)
	time.Sleep(300 * time.Millisecond)
	v, err := c.OpenSession(api.SessionRequest{App: "echoapp"})
	if err != nil {
		t.Fatal(err)
	}
	v = waitSession(t, c, v.ID, "running")
	rc, err := client.New([]string{h.url}, "", secret.AdminToken()).Relay(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	tunnel.Hello(rc, v.Token)
	if got := echo(t, rc); got != "echo hello\n" {
		t.Fatalf("relay: %q", got)
	}
}
