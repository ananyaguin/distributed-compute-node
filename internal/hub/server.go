package hub

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"dcn/internal/api"
	"dcn/internal/auth"
	"dcn/internal/blob"
)

var Version = "0.1.0" // set by the build: -ldflags "-X dcn/internal/hub.Version=..."

type Config struct {
	Dir         string
	Secret      auth.Secret
	URLs        []string // how machines reach this hub; goes into join codes
	Fingerprint string   // pinned certificate; empty behind a public certificate (Render)
	Lease       time.Duration
	PollWait    time.Duration // longest long-poll
	TickEvery   time.Duration
	MaxBlobMB   int64
	Web         http.Handler // dashboard
	PhoneURLs   []string     // where phones on the LAN open the guest page (plain HTTP)
	Now         func() time.Time
}

type Server struct {
	cfg     Config
	mu      sync.Mutex
	st      *State
	blobs   blob.Store
	dirty   bool
	changed chan struct{}

	relayReq  map[string][]api.Relay   // node ID -> viewers waiting for it
	relayWait map[string]chan net.Conn // conn ID -> the viewer's side
}

func NewServer(cfg Config) (*Server, error) {
	if cfg.Lease == 0 {
		cfg.Lease = LeaseTTL
	}
	if cfg.PollWait == 0 {
		cfg.PollWait = 20 * time.Second
	}
	if cfg.TickEvery == 0 {
		cfg.TickEvery = time.Second
	}
	if cfg.MaxBlobMB == 0 {
		cfg.MaxBlobMB = 8192
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if len(cfg.Secret) < 16 {
		return nil, errors.New("hub secret too short")
	}
	if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, st: New(), blobs: blob.Store{Dir: filepath.Join(cfg.Dir, "blobs")}, changed: make(chan struct{}),
		relayReq: map[string][]api.Relay{}, relayWait: map[string]chan net.Conn{}}
	s.st.Lease = cfg.Lease
	if b, err := os.ReadFile(s.statePath()); err == nil {
		if err := s.st.Restore(b); err != nil {
			return nil, fmt.Errorf("reading %s: %w", s.statePath(), err)
		}
		s.st.Resume(cfg.Now())
	}
	return s, nil
}

func (s *Server) statePath() string { return filepath.Join(s.cfg.Dir, "state.json") }

// notify wakes every waiting long-poll. Call with s.mu held.
func (s *Server) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
	s.dirty = true
}

func (s *Server) save() error {
	b, err := s.st.Snapshot()
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	s.dirty = false
	return os.Rename(tmp, s.statePath())
}

// Run expires leases and saves the state until ctx ends.
func (s *Server) Run(ctx context.Context) {
	tick := time.NewTicker(s.cfg.TickEvery)
	defer tick.Stop()
	lastSave := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		s.mu.Lock()
		rev := s.st.Rev
		s.st.Tick(s.cfg.Now())
		if s.st.Rev != rev {
			s.notify()
		}
		if s.dirty && time.Since(lastSave) > 2*time.Second {
			// ponytail: whole-state JSON snapshot; move to an append-only journal if jobs reach 100k tasks
			if err := s.save(); err != nil {
				fmt.Fprintln(os.Stderr, "swarm hub: saving state:", err)
			}
			lastSave = time.Now()
		}
		s.mu.Unlock()
	}
}

func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save()
}

// JoinCode makes a code new machines use to join, valid for ttl.
func (s *Server) JoinCode(ttl time.Duration) string {
	return auth.EncodeJoin(auth.Join{URLs: s.cfg.URLs, Fingerprint: s.cfg.Fingerprint, Invite: s.cfg.Secret.NewInvite(ttl, s.cfg.Now()), HubID: s.cfg.Secret.HubID()})
}

// ---------- HTTP ----------

type httpError struct {
	code int
	msg  string
}

func (e httpError) Error() string { return e.msg }

func fail(code int, format string, a ...any) error { return httpError{code, fmt.Sprintf(format, a...)} }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

type who struct{ role, id string }

func (s *Server) auth(r *http.Request) (who, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return who{}, false
	}
	role, id, ok := s.cfg.Secret.Check(tok)
	if ok && (role == auth.RoleNode || role == auth.RoleGuest) {
		s.mu.Lock()
		ok = !s.st.Revoked(id)
		s.mu.Unlock()
	}
	return who{role, id}, ok
}

type handler func(w http.ResponseWriter, r *http.Request, u who) error

// wrap checks the token (role "" = anyone with a valid token, "admin" = admin only, "open" = no token)
// and turns returned errors into JSON responses.
func (s *Server) wrap(role string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.auth(r)
		switch {
		case role == "open":
		case !ok:
			writeJSON(w, 401, map[string]string{"error": "missing or invalid token"})
			return
		case (role == "guest") != (u.role == auth.RoleGuest): // phones only on the phone port, and only phones there
			writeJSON(w, 403, map[string]string{"error": "this pass does not work here"})
			return
		case role == "admin" && u.role != auth.RoleAdmin:
			writeJSON(w, 403, map[string]string{"error": "only the cluster admin can do this"})
			return
		case role == "node" && u.role != auth.RoleNode:
			writeJSON(w, 403, map[string]string{"error": "only a joined machine can do this"})
			return
		}
		if err := h(w, r, u); err != nil {
			code := 500
			var he httpError
			if errors.As(err, &he) {
				code = he.code
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
		}
	}
}

func decode(r *http.Request, max int64, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, max)).Decode(v); err != nil {
		return fail(400, "bad request: %v", err)
	}
	return nil
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/hub", s.wrap("open", s.hubInfo))
	m.HandleFunc("POST /api/join", s.wrap("open", s.join))
	m.HandleFunc("POST /api/node/poll", s.wrap("node", s.poll))
	m.HandleFunc("POST /api/node/result", s.wrap("node", s.result))
	m.HandleFunc("PUT /api/blobs/{sha}", s.wrap("", s.putBlob))
	m.HandleFunc("GET /api/blobs/{sha}", s.wrap("", s.getBlob))
	m.HandleFunc("POST /api/jobs", s.wrap("", s.submit))
	m.HandleFunc("GET /api/jobs", s.wrap("", s.jobs))
	m.HandleFunc("GET /api/jobs/{id}", s.wrap("", s.job))
	m.HandleFunc("POST /api/jobs/{id}/cancel", s.wrap("", s.cancel))
	m.HandleFunc("DELETE /api/jobs/{id}", s.wrap("", s.deleteJob))
	m.HandleFunc("GET /api/jobs/{id}/zip", s.wrap("", s.zip))
	m.HandleFunc("GET /api/nodes", s.wrap("", s.nodes))
	m.HandleFunc("POST /api/nodes/{id}/{action}", s.wrap("admin", s.nodeAction))
	m.HandleFunc("DELETE /api/nodes/{id}", s.wrap("admin", s.removeNode))
	m.HandleFunc("POST /api/invite", s.wrap("admin", s.invite))
	m.HandleFunc("POST /api/phone/invite", s.wrap("admin", s.phoneInvite))
	m.HandleFunc("POST /api/sessions", s.wrap("", s.openSession))
	m.HandleFunc("GET /api/sessions", s.wrap("", s.sessions))
	m.HandleFunc("GET /api/sessions/{id}", s.wrap("", s.session))
	m.HandleFunc("DELETE /api/sessions/{id}", s.wrap("", s.closeSession))
	m.HandleFunc("GET /api/relay/{id}", s.wrap("", s.relay))
	if s.cfg.Web != nil {
		m.Handle("/", s.cfg.Web)
	}
	return m
}

func (s *Server) hubInfo(w http.ResponseWriter, r *http.Request, _ who) error {
	writeJSON(w, 200, map[string]any{"hubId": s.cfg.Secret.HubID(), "version": Version, "urls": s.cfg.URLs})
	return nil
}

func (s *Server) join(w http.ResponseWriter, r *http.Request, _ who) error {
	var req api.JoinRequest
	if err := decode(r, 1<<20, &req); err != nil {
		return err
	}
	if !s.cfg.Secret.CheckInvite(req.Invite, s.cfg.Now()) {
		return fail(403, "this join code has expired or is not from this cluster: ask for a new one")
	}
	s.mu.Lock()
	id := s.st.Join(req.Info, s.cfg.Now())
	s.notify()
	s.mu.Unlock()
	writeJSON(w, 200, api.JoinResponse{NodeID: id, Token: s.cfg.Secret.NodeToken(id), HubID: s.cfg.Secret.HubID()})
	return nil
}

func (s *Server) poll(w http.ResponseWriter, r *http.Request, u who) error {
	var req api.PollRequest
	if err := decode(r, 1<<20, &req); err != nil {
		return err
	}
	wait := s.cfg.PollWait
	if q, err := strconv.ParseFloat(r.URL.Query().Get("wait"), 64); err == nil && q >= 0 && time.Duration(q*float64(time.Second)) < wait {
		wait = time.Duration(q * float64(time.Second))
	}
	deadline := time.Now().Add(wait)
	s.mu.Lock()
	for {
		resp := s.st.Poll(u.id, req, s.cfg.Now())
		resp.Relays, s.relayReq[u.id] = s.relayReq[u.id], nil
		if len(resp.Tasks) > 0 || len(resp.Abort) > 0 {
			s.notify()
		}
		if len(resp.Tasks) > 0 || len(resp.Abort) > 0 || len(resp.Sessions) > 0 || len(resp.End) > 0 || len(resp.Relays) > 0 || !time.Now().Before(deadline) {
			s.mu.Unlock()
			writeJSON(w, 200, resp)
			return nil
		}
		ch := s.changed
		s.mu.Unlock()
		select {
		case <-ch:
		case <-time.After(time.Until(deadline)):
		case <-r.Context().Done():
			return nil
		}
		s.mu.Lock()
	}
}

func (s *Server) result(w http.ResponseWriter, r *http.Request, u who) error {
	var res api.Result
	if err := decode(r, 4<<20, &res); err != nil {
		return err
	}
	if len(res.Outputs) > 10000 {
		return fail(400, "too many output files")
	}
	for _, f := range res.Outputs {
		if !api.SafeRel(f.Name) {
			return fail(400, "output name %q is not allowed", f.Name)
		}
		if !s.blobs.Has(f.SHA) {
			return fail(400, "output %q was not uploaded", f.Name)
		}
	}
	s.mu.Lock()
	status := s.st.Report(u.id, res, s.cfg.Now())
	s.notify()
	s.mu.Unlock()
	writeJSON(w, 200, map[string]string{"status": status})
	return nil
}

func (s *Server) putBlob(w http.ResponseWriter, r *http.Request, u who) error {
	sha := r.PathValue("sha")
	if !blob.ValidSHA(sha) {
		return fail(400, "invalid checksum")
	}
	max := s.cfg.MaxBlobMB << 20
	if u.role == auth.RoleGuest {
		max = 64 << 20 // a picture strip is a few hundred KB
	}
	if _, err := s.blobs.Put(r.Body, sha, max); err != nil {
		if errors.Is(err, blob.ErrMismatch) {
			return fail(400, "%v", err)
		}
		return fail(413, "%v", err)
	}
	writeJSON(w, 201, map[string]string{"sha": sha})
	return nil
}

func (s *Server) getBlob(w http.ResponseWriter, r *http.Request, _ who) error {
	sha := r.PathValue("sha")
	if !s.blobs.Has(sha) {
		return fail(404, "no such file")
	}
	f, err := os.Open(s.blobs.Path(sha))
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request, u who) error {
	var sp api.JobSpec
	if err := decode(r, 64<<20, &sp); err != nil {
		return err
	}
	for _, f := range sp.Shared {
		if !s.blobs.Has(f.SHA) {
			return fail(400, "file %q was not uploaded", f.Name)
		}
	}
	for _, it := range sp.Items {
		for _, f := range it.Files {
			if !s.blobs.Has(f.SHA) {
				return fail(400, "file %q was not uploaded", f.Name)
			}
		}
	}
	by := "admin"
	s.mu.Lock()
	if u.role == auth.RoleNode {
		by = u.id
		if n := s.st.nodes[u.id]; n != nil && n.Info.Name != "" {
			by = n.Info.Name
		}
	}
	id, err := s.st.Submit(sp, by, s.cfg.Now())
	if err == nil {
		s.notify()
	}
	s.mu.Unlock()
	if err != nil {
		return fail(400, "%v", err)
	}
	writeJSON(w, 201, map[string]string{"id": id})
	return nil
}

func (s *Server) jobs(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v := s.st.Jobs()
	s.mu.Unlock()
	writeJSON(w, 200, v)
	return nil
}

func (s *Server) job(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v, ok := s.st.Job(r.PathValue("id"))
	s.mu.Unlock()
	if !ok {
		return fail(404, "no such job")
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	err := s.st.Cancel(r.PathValue("id"), s.cfg.Now())
	s.notify()
	s.mu.Unlock()
	if err != nil {
		return fail(404, "%v", err)
	}
	writeJSON(w, 200, map[string]string{"status": "canceled"})
	return nil
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	err := s.st.Delete(r.PathValue("id"))
	s.notify()
	s.mu.Unlock()
	if err != nil {
		return fail(400, "%v", err)
	}
	writeJSON(w, 200, map[string]string{"status": "deleted"})
	return nil
}

// zip streams every result file of a job as <item>/<file>, plus the log of each failed task.
func (s *Server) zip(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v, ok := s.st.Job(r.PathValue("id"))
	s.mu.Unlock()
	if !ok {
		return fail(404, "no such job")
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="dcn-%s.zip"`, v.ID))
	z := zip.NewWriter(w)
	for _, t := range v.Tasks {
		if t.State == "failed" && len(t.Tries) > 0 {
			last := t.Tries[len(t.Tries)-1]
			if f, err := z.Create("failed/" + t.Item.ID + ".log"); err == nil {
				fmt.Fprintf(f, "exit code %d %s\n%s", last.ExitCode, last.Error, last.Log)
			}
		}
		if t.State != "done" || t.Result == nil {
			continue
		}
		for _, o := range t.Result.Outputs {
			src, err := os.Open(s.blobs.Path(o.SHA))
			if err != nil {
				continue
			}
			if f, err := z.Create(t.Item.ID + "/" + o.Name); err == nil {
				io.Copy(f, src)
			}
			src.Close()
		}
	}
	return z.Close()
}

func (s *Server) nodes(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	v := s.st.Nodes(s.cfg.Now())
	s.mu.Unlock()
	writeJSON(w, 200, v)
	return nil
}

func (s *Server) nodeAction(w http.ResponseWriter, r *http.Request, _ who) error {
	a := r.PathValue("action")
	if a != "pause" && a != "resume" {
		return fail(404, "unknown action")
	}
	s.mu.Lock()
	err := s.st.SetPaused(r.PathValue("id"), a == "pause")
	s.notify()
	s.mu.Unlock()
	if err != nil {
		return fail(404, "%v", err)
	}
	writeJSON(w, 200, map[string]string{"status": a + "d"})
	return nil
}

func (s *Server) removeNode(w http.ResponseWriter, r *http.Request, _ who) error {
	s.mu.Lock()
	err := s.st.Remove(r.PathValue("id"), s.cfg.Now())
	s.notify()
	s.mu.Unlock()
	if err != nil {
		return fail(404, "%v", err)
	}
	writeJSON(w, 200, map[string]string{"status": "removed"})
	return nil
}

func (s *Server) invite(w http.ResponseWriter, r *http.Request, _ who) error {
	var req struct {
		Minutes int `json:"minutes"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
	if req.Minutes <= 0 || req.Minutes > 7*24*60 {
		req.Minutes = 60
	}
	writeJSON(w, 200, map[string]any{"code": s.JoinCode(time.Duration(req.Minutes) * time.Minute), "minutes": req.Minutes})
	return nil
}
