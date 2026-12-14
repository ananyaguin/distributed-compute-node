package hub

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"dcn/internal/api"
)

// Session is a remote app: it runs on Node and its window shows on the machine that opened it.
// ponytail: sessions are not in the snapshot; after a hub restart nodes are told to close theirs.
type Session struct {
	api.SessionView
	sent bool // the node has acknowledged the start
}

func (s *State) sessionsOn(id string) int {
	n := 0
	for _, x := range s.sessions {
		if x.NodeID == id && x.State != "ended" {
			n++
		}
	}
	return n
}

// OpenSession places an app on the best machine: one that is online, has the app and a way to show
// it, preferring free memory and idle cores, and avoiding the machine that asked.
func (s *State) OpenSession(req api.SessionRequest, by string, now time.Time) (api.SessionView, error) {
	if s.sessions == nil {
		s.sessions = map[string]*Session{}
	}
	var best *Node
	bestScore := 0
	var have, blind []string
	for _, n := range s.nodes {
		if !s.online(n, now) || !contains(n.Info.Apps, req.App) {
			continue
		}
		if n.Info.Display == "" {
			blind = append(blind, n.Info.Name)
			continue
		}
		have = append(have, n.Info.Name)
		if req.On != "" && !strings.EqualFold(req.On, n.Info.Name) {
			continue
		}
		busy := 0
		s.eachLeased(n.ID, func(_ *Task, j *Job) { busy += cpusOf(j.Spec.Needs) })
		score := n.Info.FreeMemMB + 1024*(Slots(n.Info)-busy) - 4096*s.sessionsOn(n.ID)
		if n.ID == by && req.On == "" {
			score -= 1 << 30 // only when nothing else can
		}
		if best == nil || score > bestScore || (score == bestScore && n.ID < best.ID) {
			best, bestScore = n, score
		}
	}
	if best == nil {
		if req.On != "" && len(have) > 0 {
			sort.Strings(have)
			return api.SessionView{}, fmt.Errorf("%s is not on %s (machines with it: %s)", req.App, req.On, strings.Join(have, ", "))
		}
		if len(blind) > 0 {
			sort.Strings(blind)
			return api.SessionView{}, fmt.Errorf("%s has %s but cannot show apps yet: on Linux install Xpra, on Windows Pro turn on Remote Desktop, on a Mac turn on Screen Sharing", strings.Join(blind, ", "), req.App)
		}
		return api.SessionView{}, fmt.Errorf("no online machine offers %s: install it on an idle machine running dcn", req.App)
	}
	s.sseq++
	tok := make([]byte, 24)
	rand.Read(tok)
	v := api.SessionView{ID: fmt.Sprintf("s%d", s.sseq), App: req.App, By: s.nameOf(by), Node: best.Info.Name, NodeID: best.ID,
		State: "starting", Addrs: best.Info.Addrs, Fingerprint: best.Info.TunnelFP, Token: hex.EncodeToString(tok), Created: now}
	s.sessions[v.ID] = &Session{SessionView: v}
	s.Rev++
	return v, nil
}

func (s *State) Session(id string) (api.SessionView, bool) {
	x := s.sessions[id]
	if x == nil {
		return api.SessionView{}, false
	}
	return x.SessionView, true
}

func (s *State) Sessions() []api.SessionView {
	out := []api.SessionView{}
	for _, x := range s.sessions {
		v := x.SessionView
		v.Token = ""
		out = append(out, v)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Created.After(out[b].Created) })
	return out
}

// EndSession asks the node to close the app.
func (s *State) EndSession(id string) bool {
	x := s.sessions[id]
	if x == nil {
		return false
	}
	if x.State == "starting" && !x.sent {
		x.State = "ended"
	} else if x.State != "ended" {
		x.State = "ending"
	}
	s.Rev++
	return true
}

func (s *State) pollSessions(n *Node, reported []api.SessionStatus, resp *api.PollResponse) {
	seen := map[string]bool{}
	for _, r := range reported {
		seen[r.ID] = true
		x := s.sessions[r.ID]
		if x == nil || x.NodeID != n.ID || x.State == "ended" {
			if r.State != "ended" {
				resp.End = append(resp.End, r.ID)
			}
			continue
		}
		x.sent = true
		switch {
		case r.State == "starting":
			if x.State == "ending" {
				resp.End = append(resp.End, r.ID)
			}
		case r.State == "ended":
			x.State, x.Error = "ended", r.Error
			s.Rev++
		case x.State == "ending":
			resp.End = append(resp.End, r.ID)
		case x.State == "starting" || x.Display != r.Display:
			x.State, x.Display, x.Program = "running", r.Display, r.Program
			s.Rev++
		}
	}
	for _, x := range s.sessions {
		if x.NodeID != n.ID || seen[x.ID] {
			continue
		}
		switch {
		case x.State == "starting":
			resp.Sessions = append(resp.Sessions, api.SessionStart{ID: x.ID, App: x.App, Token: x.Token})
		case x.State == "running" || x.State == "ending":
			x.State, x.Error = "ended", "the machine no longer runs it"
			s.Rev++
		}
	}
}

func (s *State) tickSessions(now time.Time) {
	for _, x := range s.sessions {
		n := s.nodes[x.NodeID]
		if x.State != "ended" && (n == nil || now.Sub(n.LastSeen) > OfflineAfter) {
			x.State, x.Error = "ended", "lost contact with "+x.Node
			s.Rev++
		}
		if x.State == "ended" && now.Sub(x.Created) > 24*time.Hour {
			delete(s.sessions, x.ID)
		}
	}
}
