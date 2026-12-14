// End-to-end tests: a real hub and real worker loops over HTTPS on 127.0.0.1. The command each task
// runs is this test binary in helper mode, so the tests work on every OS.
package e2e

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dcn/internal/api"
	"dcn/internal/auth"
	"dcn/internal/client"
	"dcn/internal/hub"
	"dcn/internal/node"
	"dcn/internal/sandbox"
	"dcn/internal/tlsutil"
)

// TestHelperProcess is the task program: dcn runs `<test binary> -test.run=TestHelperProcess -- <item> <out>`.
func TestHelperProcess(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) < i+3 {
		return
	}
	item, out := os.Args[i+1], os.Args[i+2]
	switch item {
	case "fail":
		os.Exit(3)
	case "slow":
		time.Sleep(4 * time.Second)
	}
	os.WriteFile(filepath.Join(out, "result.txt"), []byte("item="+item+"\n"), 0o644)
	os.Exit(0)
}

var secret = auth.Secret("e2e-secret-e2e-secret-e2e-secret!")

type hubProc struct {
	url, fp string
	srv     *hub.Server
	hs      *http.Server
	stop    context.CancelFunc
}

func startHub(t *testing.T, dir, addr string) *hubProc {
	t.Helper()
	cert, err := tlsutil.LoadOrCreate(dir, []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := hub.NewServer(hub.Config{Dir: dir, Secret: secret, Lease: 2 * time.Second, PollWait: 300 * time.Millisecond, TickEvery: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var ln net.Listener
	for i := 0; i < 50; i++ { // the old hub's port may take a moment to free up
		if ln, err = net.Listen("tcp", addr); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	go srv.Run(ctx)
	hs := &http.Server{Handler: srv.Handler(), TLSConfig: cert.ServerConfig()}
	go hs.ServeTLS(ln, "", "")
	h := &hubProc{url: "https://" + ln.Addr().String(), fp: cert.Fingerprint, srv: srv, hs: hs, stop: stop}
	t.Cleanup(h.close)
	return h
}

func (h *hubProc) close() {
	h.stop()
	h.hs.Close()
	h.srv.Close()
}

func machine(name string) api.NodeInfo {
	return api.NodeInfo{Name: name, OS: "test", Cores: 2, CPUShare: 100, MemMB: 8000, FreeMemMB: 4000, Tools: map[string]string{}}
}

func startNode(t *testing.T, h *hubProc, name string) context.CancelFunc {
	t.Helper()
	info := machine(name)
	res, err := client.New([]string{h.url}, h.fp, "").Join(secret.NewInvite(time.Hour, time.Now()), info)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cfg := node.Config{Dir: t.TempDir(), HubURLs: []string{h.url}, Fingerprint: h.fp, Token: res.Token,
		Info: func() api.NodeInfo { return info }, Exec: sandbox.Run, RetryEvery: 200 * time.Millisecond}
	done := make(chan struct{})
	go func() { node.Run(ctx, cfg); close(done) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func helperJob(items ...string) api.JobSpec {
	sp := api.JobSpec{Name: "helper", Argv: []string{os.Args[0], "-test.run=TestHelperProcess", "--", "{item}", "{out}"}}
	for _, it := range items {
		sp.Items = append(sp.Items, api.Item{ID: it, Value: it})
	}
	return sp
}

func admin(h *hubProc) *client.Client { return client.New([]string{h.url}, h.fp, secret.AdminToken()) }

func waitJob(t *testing.T, c *client.Client, id string, within time.Duration) api.JobView {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	v, err := c.Wait(ctx, id, 100*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("job %s: %v (last %+v)", id, err, v.Counts)
	}
	return v
}

func TestJobRunsAcrossThreeMachines(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	for _, n := range []string{"a", "b", "c"} {
		startNode(t, h, n)
	}
	c := admin(h)
	items := strings.Fields("1 2 3 4 5 6 7 8 9")
	id, err := c.Submit(helperJob(items...))
	if err != nil {
		t.Fatal(err)
	}
	v := waitJob(t, c, id, 30*time.Second)
	if v.Status != "done" || v.Counts["done"] != 9 {
		t.Fatalf("job: %+v", v.Counts)
	}
	out := t.TempDir()
	if err := c.Collect(v, out); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		b, err := os.ReadFile(filepath.Join(out, it, "result.txt"))
		if err != nil || string(b) != "item="+it+"\n" {
			t.Fatalf("item %s: %q %v", it, b, err)
		}
	}
	nodes, _ := c.Nodes()
	busy := 0
	for _, n := range nodes {
		if n.Done > 0 {
			busy++
		}
	}
	if busy < 2 {
		t.Fatalf("work did not spread: %+v", nodes)
	}
}

func TestFailingTaskIsReportedWithItsLog(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	startNode(t, h, "a")
	c := admin(h)
	id, _ := c.Submit(helperJob("ok", "fail"))
	v := waitJob(t, c, id, 30*time.Second)
	if v.Counts["done"] != 1 || v.Counts["failed"] != 1 {
		t.Fatalf("counts %+v", v.Counts)
	}
	for _, tv := range v.Tasks {
		if tv.Item.ID == "fail" && (tv.Result == nil || tv.Result.ExitCode != 3 || len(tv.Tries) != hub.MaxFailures) {
			t.Fatalf("failed task: %+v", tv)
		}
	}
}

func TestKilledMachineTaskFinishesElsewhere(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	stopA := startNode(t, h, "a")
	c := admin(h)
	id, _ := c.Submit(helperJob("slow"))
	deadline := time.Now().Add(10 * time.Second)
	for {
		v, _ := c.Job(id)
		if v.Counts["running"] == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("task never started")
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopA() // like kill -9: the task dies with the machine and nothing is reported
	startNode(t, h, "b")
	v := waitJob(t, c, id, 30*time.Second)
	if v.Counts["done"] != 1 {
		t.Fatalf("counts %+v", v.Counts)
	}
	tv := v.Tasks[0]
	if tv.Attempt < 2 || tv.Result == nil || len(tv.Result.Outputs) != 1 {
		t.Fatalf("task %+v", tv)
	}
}

func TestHubRestartMidJob(t *testing.T) {
	dir := t.TempDir()
	h := startHub(t, dir, "127.0.0.1:0")
	addr := strings.TrimPrefix(h.url, "https://")
	startNode(t, h, "a")
	startNode(t, h, "b")
	id, _ := admin(h).Submit(helperJob("slow", "slow2", "1", "2", "3"))
	time.Sleep(1500 * time.Millisecond)
	h.close()
	time.Sleep(500 * time.Millisecond)
	h2 := startHub(t, dir, addr)
	v := waitJob(t, admin(h2), id, 40*time.Second)
	if v.Status != "done" || v.Counts["done"] != 5 {
		t.Fatalf("after restart: %+v", v.Counts)
	}
}

func TestJoinRefusals(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	c := client.New([]string{h.url}, h.fp, "")
	if _, err := c.Join(secret.NewInvite(-time.Minute, time.Now()), machine("x")); err == nil {
		t.Fatal("expired invite accepted")
	}
	if _, err := c.Join("123.forged", machine("x")); err == nil {
		t.Fatal("forged invite accepted")
	}
	wrong := client.New([]string{h.url}, strings.Repeat("0", 64), "")
	if _, err := wrong.Join(secret.NewInvite(time.Hour, time.Now()), machine("x")); err == nil {
		t.Fatal("hub with the wrong certificate trusted")
	}
	if _, err := client.New([]string{h.url}, h.fp, "n.fake.token").Jobs(); err == nil {
		t.Fatal("fake token accepted")
	}
}

func TestBadOutputNameRejected(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	res, _ := client.New([]string{h.url}, h.fp, "").Join(secret.NewInvite(time.Hour, time.Now()), machine("evil"))
	c := client.New([]string{h.url}, h.fp, res.Token)
	id, _ := admin(h).Submit(helperJob("1"))
	_ = id
	resp, err := c.Poll(api.PollRequest{Info: machine("evil")}, time.Second)
	if err != nil || len(resp.Tasks) != 1 {
		t.Fatalf("poll: %v %+v", err, resp)
	}
	a := resp.Tasks[0]
	bad := api.Result{TaskID: a.TaskID, Attempt: a.Attempt, Outputs: []api.File{{Name: "../../evil", SHA: strings.Repeat("a", 64)}}}
	if _, err := c.Report(bad); err == nil {
		t.Fatal("output name with .. accepted")
	}
}
