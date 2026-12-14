package hub

import (
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"dcn/internal/api"
)

// PhoneHandler serves phones on the LAN over plain HTTP (a phone cannot trust the hub's own
// certificate): the guest page, joining with a phone invite, and the three calls a guest needs to
// take picture strips and hand them back. Nothing else is reachable here, and only guest passes work.
func (s *Server) PhoneHandler(page http.Handler) http.Handler {
	m := http.NewServeMux()
	m.Handle("GET /p", page)
	m.Handle("GET /p/", page)
	m.HandleFunc("POST /api/phone/join", s.wrap("open", s.phoneJoin))
	m.HandleFunc("POST /api/node/poll", s.wrap("guest", s.poll))
	m.HandleFunc("POST /api/node/result", s.wrap("guest", s.result))
	m.HandleFunc("PUT /api/blobs/{sha}", s.wrap("guest", s.putBlob))
	return m
}

func (s *Server) phoneJoin(w http.ResponseWriter, r *http.Request, _ who) error {
	var req struct {
		Invite string `json:"invite"`
		Name   string `json:"name"`
		Cores  int    `json:"cores"`
		MemMB  int    `json:"memMB"`
	}
	if err := decode(r, 1<<12, &req); err != nil {
		return err
	}
	if !s.cfg.Secret.CheckGuestInvite(req.Invite, s.cfg.Now()) {
		return fail(403, "this code has expired: scan the new one on the screen")
	}
	name := strings.TrimSpace(req.Name)
	if r := []rune(name); len(r) > 24 {
		name = string(r[:24])
	}
	if name == "" {
		name = "Phone"
	}
	info := api.NodeInfo{Name: name, OS: "phone", Arch: "browser", Cores: min(max(req.Cores, 1), 8), CPUShare: 100,
		MemMB: min(max(req.MemMB, 1024), 8192), CPUPct: -1, Tools: map[string]string{}}
	s.mu.Lock()
	id := s.st.JoinGuest(info, s.cfg.Now())
	s.notify()
	s.mu.Unlock()
	writeJSON(w, 200, api.JoinResponse{NodeID: id, Token: s.cfg.Secret.GuestToken(id), HubID: s.cfg.Secret.HubID()})
	return nil
}

// phoneInvite returns the link phones open, and the same link as a QR code to show on screen.
func (s *Server) phoneInvite(w http.ResponseWriter, _ *http.Request, _ who) error {
	if len(s.cfg.PhoneURLs) == 0 {
		return fail(409, "phones cannot reach this hub: it has no network address")
	}
	link := s.cfg.PhoneURLs[0] + "#" + s.cfg.Secret.NewGuestInvite(2*time.Hour, s.cfg.Now())
	png, err := qrcode.Encode(link, qrcode.Medium, 512)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"url": link, "urls": s.cfg.PhoneURLs, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
	return nil
}
