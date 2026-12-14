package node

import (
	"context"
	"sync"

	"dcn/internal/api"
)

// App is a running remote app: its display server listens at Target on this machine.
type App struct {
	Target  string // host:port of the display server (Xpra, RDP, VNC)
	Display string // xpra, rdp or vnc
	Program string // RDP RemoteApp: the program to show
	Done    <-chan error
	Stop    func()
}

type session struct {
	start  api.SessionStart
	status api.SessionStatus
	stop   chan struct{}
	once   sync.Once
}

func (w *worker) sessionStatuses() []api.SessionStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []api.SessionStatus
	for _, s := range w.sess {
		out = append(out, s.status)
	}
	return out
}

// forgetEnded drops sessions whose end the hub has now heard about.
func (w *worker) forgetEnded(sent []api.SessionStatus) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, st := range sent {
		if s := w.sess[st.ID]; s != nil && st.State == "ended" {
			delete(w.sess, st.ID)
		}
	}
}

func (w *worker) setStatus(s *session, st api.SessionStatus) {
	w.mu.Lock()
	st.ID = s.start.ID
	s.status = st
	w.mu.Unlock()
}

func (w *worker) endSession(id string) {
	w.mu.Lock()
	s := w.sess[id]
	w.mu.Unlock()
	if s != nil {
		s.once.Do(func() { close(s.stop) })
	}
}

func (w *worker) startSession(ctx context.Context, st api.SessionStart) {
	w.mu.Lock()
	if w.sess[st.ID] != nil {
		w.mu.Unlock()
		return
	}
	s := &session{start: st, status: api.SessionStatus{ID: st.ID, State: "starting"}, stop: make(chan struct{})}
	w.sess[st.ID] = s
	w.mu.Unlock()
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		if w.cfg.StartApp == nil || w.cfg.Tunnel == nil {
			w.setStatus(s, api.SessionStatus{State: "ended", Error: "this machine does not host apps"})
			return
		}
		w.cfg.Logf("opening %s for session %s", st.App, st.ID)
		app, err := w.cfg.StartApp(ctx, st.App)
		if err != nil {
			w.cfg.Logf("could not open %s: %v", st.App, err)
			w.setStatus(s, api.SessionStatus{State: "ended", Error: err.Error()})
			return
		}
		w.cfg.Tunnel.Add(st.Token, app.Target)
		w.setStatus(s, api.SessionStatus{State: "running", Display: app.Display, Program: app.Program})
		var why string
		select {
		case err := <-app.Done:
			why = "the app closed"
			if err != nil {
				why = "the app stopped: " + err.Error()
			}
		case <-s.stop:
			app.Stop()
		case <-ctx.Done():
			app.Stop()
		}
		w.cfg.Tunnel.Remove(st.Token)
		w.cfg.Logf("session %s (%s) ended %s", st.ID, st.App, why)
		w.setStatus(s, api.SessionStatus{State: "ended", Error: why})
	}()
}

func (w *worker) relay(ctx context.Context, r api.Relay) {
	if w.cfg.Tunnel == nil {
		return
	}
	go func() {
		c, err := w.c.RelayAs(ctx, r.Session, r.Conn)
		if err != nil {
			w.cfg.Logf("relay for session %s: %v", r.Session, err)
			return
		}
		w.cfg.Tunnel.Handle(c)
	}()
}
