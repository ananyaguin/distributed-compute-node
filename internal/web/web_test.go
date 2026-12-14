package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBothWindowsCanSendWork(t *testing.T) {
	for name, h := range map[string]http.Handler{"dashboard": Handler(), "app": App()} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		body := w.Body.String()
		if !strings.Contains(body, "window.swarmSend") || !strings.Contains(body, "swarmFetch") || strings.Count(body, "</body>") != 1 {
			t.Fatalf("%s page has no Send to swarm dialog", name)
		}
	}
}

func TestPhonePageAndItsWorker(t *testing.T) {
	h := Phone()
	for path, want := range map[string]string{"/p": "Lend this phone to the swarm", "/p/work.js": "onmessage"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/p", nil))
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "worker-src 'self'") {
		t.Fatal("the phone page's policy blocks its own worker")
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/p/other", nil))
	if w.Code != 404 {
		t.Fatalf("/p/other: %d", w.Code)
	}
}
