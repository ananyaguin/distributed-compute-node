package hub

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"time"

	"dcn/internal/api"
	"dcn/internal/auth"
	"dcn/internal/tunnel"
)

func (s *Server) openSession(w http.ResponseWriter, r *http.Request, u who) error {
	var req api.SessionRequest
	if err := decode(r, 1<<16, &req); err != nil {
		return err
	}
	by := ""
	if u.role == auth.RoleNode {
		by = u.id
	}
	s.mu.Lock()
	v, err := s.st.OpenSession(req, by, s.cfg.Now())
	if err == nil {
		s.notify()
	}
	s.mu.Unlock()
	if err != nil {
		return fail(409, "%v", err)
	}
	writeJSON(w, 201, v)
	return nil
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v := s.st.Sessions()
	s.mu.Unlock()
	writeJSON(w, 200, v)
	return nil
}

func (s *Server) session(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v, ok := s.st.Session(r.PathValue("id"))
	s.mu.Unlock()
	if !ok {
		return fail(404, "no such session")
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Server) closeSession(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	ok := s.st.EndSession(r.PathValue("id"))
	if ok {
		s.notify()
	}
	s.mu.Unlock()
	if !ok {
		return fail(404, "no such session")
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
	return nil
}

// upgrade takes over the connection after a WebSocket-style handshake.
func upgrade(w http.ResponseWriter, r *http.Request) (net.Conn, error) {
	h, ok := w.(http.Hijacker)
	if !ok {
		return nil, fail(400, "the relay needs HTTP/1.1")
	}
	c, rw, err := h.Hijack()
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
	if err := rw.Flush(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// relay joins a viewer and the worker running its session. The viewer arrives first; the worker is
// asked through its long-poll to connect back with the same conn ID.
func (s *Server) relay(w http.ResponseWriter, r *http.Request, u who) error {
	id, connID := r.PathValue("id"), r.URL.Query().Get("conn")
	s.mu.Lock()
	v, ok := s.st.Session(id)
	if connID != "" { // the worker answering
		ch := s.relayWait[connID]
		delete(s.relayWait, connID)
		s.mu.Unlock()
		if !ok || ch == nil || u.role != auth.RoleNode || u.id != v.NodeID {
			return fail(404, "no viewer is waiting")
		}
		c, err := upgrade(w, r)
		if err != nil {
			return err
		}
		ch <- c
		return nil
	}
	if !ok || v.State != "running" {
		s.mu.Unlock()
		return fail(404, "the session is not running")
	}
	b := make([]byte, 12)
	rand.Read(b)
	connID = hex.EncodeToString(b)
	ch := make(chan net.Conn, 1)
	s.relayWait[connID] = ch
	s.relayReq[v.NodeID] = append(s.relayReq[v.NodeID], api.Relay{Session: id, Conn: connID})
	s.notify()
	s.mu.Unlock()
	var worker net.Conn
	select {
	case worker = <-ch:
	case <-time.After(15 * time.Second):
	case <-r.Context().Done():
	}
	if worker == nil {
		s.mu.Lock()
		delete(s.relayWait, connID)
		s.mu.Unlock()
		return fail(504, "%s did not answer", v.Node)
	}
	viewer, err := upgrade(w, r)
	if err != nil {
		worker.Close()
		return err
	}
	tunnel.Pipe(viewer, worker)
	return nil
}
