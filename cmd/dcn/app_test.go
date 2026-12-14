package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dcn/internal/client"
)

func appServer(t *testing.T) (*desktop, *httptest.Server) {
	t.Setenv("DCN_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d := newDesktop(ctx)
	d.hubAddr = "127.0.0.1:0"
	srv := httptest.NewServer(nil)
	srv.Config.Handler = d.handler([]string{strings.TrimPrefix(srv.URL, "http://")})
	t.Cleanup(srv.Close)
	t.Cleanup(d.stop)
	return d, srv
}

func call(t *testing.T, srv *httptest.Server, method, path, body string, hdr map[string]string) (int, map[string]any) {
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if hdr["Host"] != "" {
		req.Host = hdr["Host"]
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var v map[string]any
	json.NewDecoder(r.Body).Decode(&v)
	return r.StatusCode, v
}

var ours = map[string]string{"X-DCN": "1", "Content-Type": "application/json"}

func TestAppRefusesOtherSitesAndHosts(t *testing.T) {
	_, srv := appServer(t)
	if code, _ := call(t, srv, "GET", "/local/state", "", map[string]string{"Host": "evil.example:7349"}); code != 403 {
		t.Fatalf("other host: %d", code)
	}
	if code, _ := call(t, srv, "POST", "/local/pause", `{"paused":true}`, nil); code != 403 {
		t.Fatalf("post without our header: %d", code)
	}
	if code, v := call(t, srv, "GET", "/local/state", "", nil); code != 200 || v["role"] != "" {
		t.Fatalf("state: %d %v", code, v)
	}
}

func TestAppStartsAGroup(t *testing.T) {
	_, srv := appServer(t)
	if code, v := call(t, srv, "POST", "/local/start", `{}`, ours); code != 200 {
		t.Fatalf("start: %d %v", code, v)
	}
	_, v := call(t, srv, "GET", "/local/state", "", nil)
	tok, _ := v["token"].(string)
	if v["role"] != "hub" || !strings.HasPrefix(tok, "a.") {
		t.Fatalf("state after start: %v", v)
	}
	var a access
	if err := load(adminFile(), &a); err != nil {
		t.Fatal(err)
	}
	c := client.New(a.URLs, a.Fingerprint, a.Token)
	for i := 0; ; i++ {
		nodes, err := c.Nodes()
		if err == nil && len(nodes) == 1 {
			break
		}
		if i > 100 {
			t.Fatalf("this machine never worked for its group: %v %v", nodes, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code, v := call(t, srv, "GET", "/", "", nil); code != 200 && v == nil {
		t.Fatalf("dashboard: %d", code)
	}
}

func TestAppSaysWhatIsWrongWithACode(t *testing.T) {
	_, srv := appServer(t)
	code, v := call(t, srv, "POST", "/local/join", `{"code":"not a code"}`, ours)
	if code != 400 || v["error"] == "" {
		t.Fatalf("%d %v", code, v)
	}
}

func TestAppPauseIsRemembered(t *testing.T) {
	d, srv := appServer(t)
	call(t, srv, "POST", "/local/pause", `{"paused":true}`, ours)
	if !d.hold(false) {
		t.Fatal("not paused")
	}
	d2 := newDesktop(context.Background())
	if !d2.hold(false) {
		t.Fatal("pause forgotten")
	}
	call(t, srv, "POST", "/local/battery", `{"on":false}`, ours)
	call(t, srv, "POST", "/local/pause", `{"paused":false}`, ours)
	if d.hold(false) || !d.hold(true) {
		t.Fatal("battery rule wrong")
	}
}

func TestMemberWindowReachesTheHubWithItsToken(t *testing.T) {
	var got []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"j1"}`))
	}))
	defer hub.Close()
	d, srv := appServer(t)
	d.mu.Lock()
	d.role, d.live = "node", newLive(access{URLs: []string{hub.URL}, Token: "n.abc.mac"})
	d.mu.Unlock()
	if code, _ := call(t, srv, "POST", "/api/jobs", `{}`, nil); code != 403 {
		t.Fatalf("without our header: %d", code) // another site must not run work on the swarm
	}
	if code, v := call(t, srv, "POST", "/api/jobs", `{}`, ours); code != 200 || v["id"] != "j1" {
		t.Fatalf("submit: %d %v", code, v)
	}
	if len(got) != 1 || got[0] != "POST /api/jobs Bearer n.abc.mac" {
		t.Fatalf("hub saw %q", got)
	}
}
