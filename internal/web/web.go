// Package web is dcn's pages: the group dashboard (one page that reads the hub's JSON API) and the
// app's own window.
package web

import (
	"bytes"
	_ "embed"
	"net/http"

	"dcn/internal/appicon"
)

var (
	//go:embed index.html
	page []byte
	//go:embed app.html
	appPage []byte
	//go:embed send.html
	send []byte // the Send to swarm dialog, in both pages
	//go:embed phone.html
	phonePage []byte
	//go:embed phone-work.js
	phoneWork []byte
	icon      = appicon.PNG(64)
)

func init() {
	end := []byte("</body>")
	page = bytes.Replace(page, end, append(append([]byte{}, send...), end...), 1)
	appPage = bytes.Replace(appPage, end, append(append([]byte{}, send...), end...), 1)
}

func serve(b []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/icon.png" {
			w.Header().Set("Content-Type", "image/png")
			w.Write(icon)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; img-src 'self' data: blob:; worker-src 'self'")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Write(b)
	})
}

// Handler serves the group dashboard at / (and the icon).
func Handler() http.Handler {
	h := serve(page)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/icon.png" {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// App serves the app's window.
func App() http.Handler { return serve(appPage) }

// Phone serves the page phones open from the QR code (/p) and its worker (/p/work.js).
func Phone() http.Handler {
	h := serve(phonePage)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p":
			h.ServeHTTP(w, r)
		case "/p/work.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write(phoneWork)
		default:
			http.NotFound(w, r)
		}
	})
}
