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
