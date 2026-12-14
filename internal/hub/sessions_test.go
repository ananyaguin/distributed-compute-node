package hub

import (
	"strings"
	"testing"

	"dcn/internal/api"
)

func appMachine(name string, freeMB int, apps ...string) api.NodeInfo {
	in := machine(name, 8, 0)
	in.FreeMemMB, in.Apps, in.Display = freeMB, apps, "xpra"
	return in
}

func sessPoll(s *State, id string, sec0 int, st ...api.SessionStatus) api.PollResponse {
	return s.Poll(id, api.PollRequest{Info: s.nodes[id].Info, Sessions: st}, sec(sec0))
}

func TestOpenPicksTheIdleMachineWithTheApp(t *testing.T) {
	s := newState()
	me := s.Join(appMachine("weak", 9000, "chrome"), sec(0))
	small := s.Join(appMachine("small", 2000, "chrome"), sec(0))
	big := s.Join(appMachine("big", 20000, "chrome", "code"), sec(0))
	none := s.Join(appMachine("noapp", 30000), sec(0))
	for _, id := range []string{me, small, big, none} {
		sessPoll(s, id, 1)
	}
	v, err := s.OpenSession(api.SessionRequest{App: "chrome"}, me, sec(2))
	if err != nil || v.NodeID != big || v.Node != "big" || v.State != "starting" || v.Token == "" {
		t.Fatalf("%+v %v", v, err)
	}
	if v2, _ := s.OpenSession(api.SessionRequest{App: "chrome", On: "small"}, me, sec(2)); v2.NodeID != small {
		t.Fatalf("--on ignored: %+v", v2)
	}
	if _, err := s.OpenSession(api.SessionRequest{App: "gimp"}, me, sec(2)); err == nil || !strings.Contains(err.Error(), "gimp") {
		t.Fatalf("missing app: %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	s := newState()
	me := s.Join(appMachine("weak", 1000, "chrome"), sec(0))
	w := s.Join(appMachine("big", 20000, "chrome"), sec(0))
	sessPoll(s, w, 1)
	v, _ := s.OpenSession(api.SessionRequest{App: "chrome"}, me, sec(2))
	r := sessPoll(s, w, 3)
	if len(r.Sessions) != 1 || r.Sessions[0].ID != v.ID || r.Sessions[0].Token != v.Token || r.Sessions[0].App != "chrome" {
		t.Fatalf("start not sent: %+v", r)
	}
	r = sessPoll(s, w, 4, api.SessionStatus{ID: v.ID, State: "running", Display: "xpra"})
	if len(r.Sessions) != 0 {
		t.Fatal("start sent again after the node reported it")
	}
	if got, _ := s.Session(v.ID); got.State != "running" || got.Display != "xpra" {
		t.Fatalf("%+v", got)
	}
	s.EndSession(v.ID)
	r = sessPoll(s, w, 5, api.SessionStatus{ID: v.ID, State: "running", Display: "xpra"})
	if len(r.End) != 1 || r.End[0] != v.ID {
		t.Fatalf("end not sent: %+v", r)
	}
	sessPoll(s, w, 6, api.SessionStatus{ID: v.ID, State: "ended"})
	if got, _ := s.Session(v.ID); got.State != "ended" {
		t.Fatalf("%+v", got)
	}
}

func TestSessionsOfALostMachineEnd(t *testing.T) {
	s := newState()
	w := s.Join(appMachine("big", 20000, "chrome"), sec(0))
	sessPoll(s, w, 1)
	v, _ := s.OpenSession(api.SessionRequest{App: "chrome"}, "", sec(1))
	s.Tick(sec(1 + int(OfflineAfter.Seconds()) + 2))
	if got, _ := s.Session(v.ID); got.State != "ended" || got.Error == "" {
		t.Fatalf("%+v", got)
	}
}

func TestUnknownSessionIsEnded(t *testing.T) {
	s := newState()
	w := s.Join(appMachine("big", 20000, "chrome"), sec(0))
	r := sessPoll(s, w, 1, api.SessionStatus{ID: "s99", State: "running"})
	if len(r.End) != 1 || r.End[0] != "s99" {
		t.Fatalf("%+v", r)
	}
}

func TestAppWithoutDisplaySaysWhatIsMissing(t *testing.T) {
	s := newState()
	in := appMachine("desk", 9000, "chrome")
	in.Display = ""
	id := s.Join(in, sec(0))
	sessPoll(s, id, 1)
	_, err := s.OpenSession(api.SessionRequest{App: "chrome"}, "", sec(2))
	if err == nil || !strings.Contains(err.Error(), "desk has chrome but cannot show apps") {
		t.Fatalf("%v", err)
	}
}
