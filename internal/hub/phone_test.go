package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dcn/internal/auth"
)

func phoneServers(t *testing.T) (*Server, *httptest.Server, *httptest.Server) {
	s, err := NewServer(Config{Dir: t.TempDir(), Secret: auth.NewSecret(), Web: http.NotFoundHandler(), PhoneURLs: []string{"http://192.168.1.5:7343/p"}})
	if err != nil {
		t.Fatal(err)
	}
	main, phone := httptest.NewServer(s.Handler()), httptest.NewServer(s.PhoneHandler(http.NotFoundHandler()))
	t.Cleanup(main.Close)
	t.Cleanup(phone.Close)
	return s, main, phone
}

func send(t *testing.T, srv *httptest.Server, method, path, tok, body string) (int, map[string]any) {
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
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

func TestPhonesJoinWithTheirOwnCodeAndOnlyWork(t *testing.T) {
	s, main, phone := phoneServers(t)
	admin := s.cfg.Secret.AdminToken()

	if code, _ := send(t, phone, "POST", "/api/phone/join", "", `{"invite":"`+s.cfg.Secret.NewInvite(time.Hour, time.Now())+`","name":"x"}`); code != 403 {
		t.Fatalf("a machine's invite let a phone join: %d", code)
	}
	code, v := send(t, main, "POST", "/api/phone/invite", admin, `{}`)
	link, _ := v["url"].(string)
	qr, _ := v["qr"].(string)
	if code != 200 || !strings.HasPrefix(link, "http://192.168.1.5:7343/p#") || !strings.HasPrefix(qr, "data:image/png;base64,") {
		t.Fatalf("invite: %d %v", code, v)
	}
	invite := link[strings.Index(link, "#")+1:]
	code, v = send(t, phone, "POST", "/api/phone/join", "", `{"invite":"`+invite+`","name":"Ana's phone","cores":4}`)
	tok, _ := v["token"].(string)
	if code != 200 || !strings.HasPrefix(tok, "g.ph") {
		t.Fatalf("join: %d %v", code, v)
	}

	if code, _ := send(t, phone, "POST", "/api/node/poll?wait=0", tok, `{"info":{"cores":4}}`); code != 200 {
		t.Fatalf("phone poll: %d", code)
	}
	if code, _ := send(t, phone, "PUT", "/api/blobs/2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", tok, "hello"); code != 201 {
		t.Fatalf("phone upload: %d", code)
	}
	for _, c := range []struct{ method, path string }{{"GET", "/api/jobs"}, {"POST", "/api/jobs"}, {"POST", "/api/node/poll?wait=0"}, {"GET", "/api/nodes"}} {
		if code, _ := send(t, main, c.method, c.path, tok, `{}`); code != 403 {
			t.Fatalf("phone pass on %s %s: %d, want 403", c.method, c.path, code)
		}
	}
	if code, _ := send(t, phone, "POST", "/api/node/poll?wait=0", admin, `{}`); code != 403 {
		t.Fatalf("the phone port took a non-phone pass: %d", code)
	}
	if code, _ := send(t, phone, "GET", "/api/jobs", tok, ""); code != 404 {
		t.Fatalf("the phone port serves more than phones need: %d", code)
	}

	_, v = send(t, main, "GET", "/api/nodes", admin, "")
	_ = v // nodes is a list; checked below
	req, _ := http.NewRequest("GET", main.URL+"/api/nodes", nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	r, _ := http.DefaultClient.Do(req)
	var ns []struct {
		Guest bool `json:"guest"`
		Info  struct{ Name string }
	}
	json.NewDecoder(r.Body).Decode(&ns)
	r.Body.Close()
	if len(ns) != 1 || !ns[0].Guest || ns[0].Info.Name != "Ana's phone" {
		t.Fatalf("nodes: %+v", ns)
	}
}
