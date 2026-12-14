package hub

import (
	"fmt"
	"testing"
	"time"

	"dcn/internal/api"
)

var t0 = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func sec(n int) time.Time { return t0.Add(time.Duration(n) * time.Second) }

func newState() *State {
	s := New()
	n := 0
	s.NewID = func() string { n++; return fmt.Sprintf("n%d", n) }
	return s
}

func machine(name string, cores int, gpus int, tools ...string) api.NodeInfo {
	in := api.NodeInfo{Name: name, OS: "linux", Arch: "amd64", Cores: cores, CPUShare: 100, MemMB: 16000, FreeMemMB: 8000, Tools: map[string]string{}}
	for _, t := range tools {
		in.Tools[t] = "1.0"
	}
	for i := 0; i < gpus; i++ {
		in.GPUs = append(in.GPUs, api.GPU{Name: "RTX", Vendor: "nvidia"})
	}
	return in
}

func spec(n int, needs api.Needs) api.JobSpec {
	sp := api.JobSpec{Name: "test", Argv: []string{"echo", "{item}"}, Needs: needs}
	for i := 0; i < n; i++ {
		sp.Items = append(sp.Items, api.Item{ID: fmt.Sprint(i), Value: fmt.Sprint(i)})
	}
	return sp
}

func held(as ...api.Assignment) []api.Running {
	var r []api.Running
	for _, a := range as {
		r = append(r, api.Running{TaskID: a.TaskID, Attempt: a.Attempt})
	}
	return r
}

func poll(s *State, id string, now time.Time, running ...api.Assignment) []api.Assignment {
	return s.Poll(id, api.PollRequest{Info: s.nodes[id].Info, Running: held(running...)}, now).Tasks
}

func done(a api.Assignment, sha string) api.Result {
	return api.Result{TaskID: a.TaskID, Attempt: a.Attempt, Outputs: []api.File{{Name: "out.txt", SHA: sha, Size: 1}}}
}

func failed(a api.Assignment) api.Result {
	return api.Result{TaskID: a.TaskID, Attempt: a.Attempt, ExitCode: 1, Log: "boom"}
}

func mustSubmit(t *testing.T, s *State, sp api.JobSpec) string {
	t.Helper()
	id, err := s.Submit(sp, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func status(s *State, job string) string { v, _ := s.Job(job); return v.Status }

func TestMatchingByToolsAndGPU(t *testing.T) {
	s := newState()
	a := s.Join(machine("cpu-box", 8, 0, "ffmpeg"), t0)
	b := s.Join(machine("gpu-box", 8, 1, "blender"), t0)
	render := mustSubmit(t, s, spec(1, api.Needs{Tools: []string{"blender"}, GPU: true}))
	video := mustSubmit(t, s, spec(1, api.Needs{Tools: []string{"ffmpeg"}}))
	mustSubmit(t, s, spec(1, api.Needs{Tools: []string{"matlab"}}))
	ga, gb := poll(s, a, sec(1)), poll(s, b, sec(1))
	if len(ga) != 1 || ga[0].JobID != video {
		t.Fatalf("cpu box got %+v", ga)
	}
	if len(gb) != 1 || gb[0].JobID != render {
		t.Fatalf("gpu box got %+v", gb)
	}
}

func TestOneGPUTaskPerGPUAndCPUSlots(t *testing.T) {
	s := newState()
	b := s.Join(machine("gpu-box", 16, 1), t0)
	mustSubmit(t, s, spec(3, api.Needs{GPU: true}))
	if got := poll(s, b, sec(1)); len(got) != 1 {
		t.Fatalf("one GPU, got %d GPU tasks", len(got))
	}
	in := machine("small", 4, 0)
	in.CPUShare = 50
	a := s.Join(in, t0)
	mustSubmit(t, s, spec(5, api.Needs{CPUs: 1}))
	first := poll(s, a, sec(2))
	if len(first) != 2 {
		t.Fatalf("4 cores at 50%% should take 2 tasks, took %d", len(first))
	}
	if got := poll(s, a, sec(3), first...); len(got) != 0 {
		t.Fatalf("slots full, still got %d", len(got))
	}
	mustSubmit(t, s, spec(1, api.Needs{CPUs: 8}))
	s.Report(a, done(first[0], "x"), sec(4))
	s.Report(a, done(first[1], "x"), sec(4))
	for _, g := range poll(s, a, sec(5)) {
		if g.Needs.CPUs == 8 {
			t.Fatal("8-CPU task given to a machine offering 2")
		}
	}
}

func TestLeaseExpiryRequeuesAndStaleResultIgnored(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 4, 0), t0)
	b := s.Join(machine("b", 4, 0), t0)
	job := mustSubmit(t, s, spec(1, api.Needs{}))
	ga := poll(s, a, sec(1))
	poll(s, a, sec(20), ga...) // renews to 50
	s.Tick(sec(45))
	if got := poll(s, b, sec(45)); len(got) != 0 {
		t.Fatal("task requeued while its lease was renewed")
	}
	s.Tick(sec(51))
	gb := poll(s, b, sec(52))
	if len(gb) != 1 || gb[0].Attempt != ga[0].Attempt+1 {
		t.Fatalf("expected reassignment with a new attempt, got %+v", gb)
	}
	if r := s.Report(a, done(ga[0], "late"), sec(53)); r != "stale" {
		t.Fatalf("late result: %s", r)
	}
	if r := s.Report(b, done(gb[0], "good"), sec(54)); r != "accepted" {
		t.Fatalf("result: %s", r)
	}
	v, _ := s.Job(job)
	if v.Status != "done" || v.Tasks[0].Result.Outputs[0].SHA != "good" {
		t.Fatalf("job %+v", v)
	}
}

func TestTaskMissingFromNodeIsRequeued(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 4, 0), t0)
	poll(s, a, sec(1)) // nothing yet
	mustSubmit(t, s, spec(1, api.Needs{}))
	g := poll(s, a, sec(2))
	if len(g) != 1 {
		t.Fatal("no task")
	}
	// The node restarted and lost the task: it polls without it.
	again := poll(s, a, sec(10))
	if len(again) != 1 || again[0].Attempt != g[0].Attempt+1 {
		t.Fatalf("lost task not requeued: %+v", again)
	}
}

func TestFailureRetriesElsewhereThenFails(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 1, 0), t0)
	b := s.Join(machine("b", 1, 0), t0)
	job := mustSubmit(t, s, spec(1, api.Needs{}))
	ga := poll(s, a, sec(1))
	s.Report(a, failed(ga[0]), sec(2))
	if got := poll(s, a, sec(3)); len(got) != 0 {
		t.Fatal("failed task went straight back to the machine it failed on")
	}
	gb := poll(s, b, sec(3))
	s.Report(b, failed(gb[0]), sec(4))
	ga = poll(s, a, sec(5)) // every machine failed once: any may retry
	if len(ga) != 1 {
		t.Fatal("third try not given")
	}
	s.Report(a, failed(ga[0]), sec(6))
	v, _ := s.Job(job)
	if v.Status != "done" || v.Tasks[0].State != "failed" || len(v.Tasks[0].Tries) != 3 || v.Counts["failed"] != 1 {
		t.Fatalf("after 3 failures: %+v", v)
	}
}

func TestVerifyAgreementDisputeAndQuarantine(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 1, 0), t0)
	b := s.Join(machine("b", 1, 0), t0)
	c := s.Join(machine("c", 1, 0), t0)
	sp := spec(3, api.Needs{})
	sp.Verify = true
	job := mustSubmit(t, s, sp)
	run := func(node string, at int, sha string) string {
		g := poll(s, node, sec(at))
		if len(g) != 1 {
			t.Fatalf("%s got %d tasks at %d", node, len(g), at)
		}
		s.Report(node, done(g[0], sha), sec(at))
		return g[0].TaskID
	}
	first := run(a, 1, "x")
	if next := run(a, 2, "x"); next == first {
		t.Fatal("same machine asked to verify itself")
	}
	v, _ := s.Job(job)
	if v.Counts["done"] != 0 {
		t.Fatal("single copy counted as done in a verified job")
	}
	// Drive all three tasks: b always disagrees.
	for i := 0; i < 40 && status(s, job) != "done"; i++ {
		for _, n := range []string{a, b, c} {
			for _, g := range poll(s, n, sec(10+i)) {
				sha := "x"
				if n == b {
					sha = "y"
				}
				s.Report(n, done(g, sha), sec(10+i))
			}
		}
	}
	v, _ = s.Job(job)
	if v.Status != "done" || v.Counts["done"] != 3 {
		t.Fatalf("verified job: %+v", v.Counts)
	}
	for _, tv := range v.Tasks {
		if tv.Result.Outputs[0].SHA != "x" {
			t.Fatalf("task %s kept the minority result", tv.ID)
		}
	}
	var bs api.NodeView
	for _, n := range s.Nodes(sec(60)) {
		if n.ID == b {
			bs = n
		}
	}
	if bs.State != "quarantined" || bs.Strikes < 2 {
		t.Fatalf("cheater: %+v", bs)
	}
	mustSubmit(t, s, spec(1, api.Needs{}))
	if got := poll(s, b, sec(61)); len(got) != 0 {
		t.Fatal("quarantined machine got work")
	}
}

func TestCancelAbortsRunningTasks(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 2, 0), t0)
	job := mustSubmit(t, s, spec(4, api.Needs{}))
	g := poll(s, a, sec(1))
	if err := s.Cancel(job, sec(2)); err != nil {
		t.Fatal(err)
	}
	resp := s.Poll(a, api.PollRequest{Info: s.nodes[a].Info, Running: held(g...)}, sec(3))
	if len(resp.Abort) != 2 || len(resp.Tasks) != 0 {
		t.Fatalf("abort %v tasks %v", resp.Abort, resp.Tasks)
	}
	if status(s, job) != "canceled" {
		t.Fatal(status(s, job))
	}
}

func TestPausedAndUnknownNodes(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 2, 0), t0)
	mustSubmit(t, s, spec(2, api.Needs{}))
	if err := s.SetPaused(a, true); err != nil {
		t.Fatal(err)
	}
	resp := s.Poll(a, api.PollRequest{Info: s.nodes[a].Info}, sec(1))
	if len(resp.Tasks) != 0 || !resp.Paused {
		t.Fatalf("paused node: %+v", resp)
	}
	if got := s.Poll(a, api.PollRequest{Info: s.nodes[a].Info, Paused: true}, sec(1)); len(got.Tasks) != 0 {
		t.Fatal("node paused locally still got work")
	}
	// A hub that lost its state (Render restart) still serves a node whose token is valid.
	resp = s.Poll("nX", api.PollRequest{Info: machine("x", 2, 0)}, sec(2))
	if len(resp.Tasks) != 2 {
		t.Fatalf("unknown node: %+v", resp)
	}
}

func TestSubmitValidation(t *testing.T) {
	s := newState()
	bad := []api.JobSpec{
		{Name: "x", Items: []api.Item{{ID: "1"}}},
		{Name: "x", Argv: []string{"echo"}},
		{Name: "x", Argv: []string{"echo"}, Items: []api.Item{{ID: "1"}, {ID: "1"}}},
		{Name: "x", Argv: []string{"echo"}, Items: []api.Item{{ID: "1", Files: []api.File{{Name: "../x", SHA: "ab"}}}}},
		{Name: "x", Argv: []string{"echo"}, Items: []api.Item{{ID: "1"}}, Shared: []api.File{{Name: "/etc/passwd", SHA: "ab"}}},
		{Name: "x", Argv: []string{"echo"}, Items: []api.Item{{ID: "a/b"}}},
	}
	for i, sp := range bad {
		if _, err := s.Submit(sp, "admin", t0); err == nil {
			t.Errorf("bad spec %d accepted", i)
		}
	}
}

func TestSnapshotKeepsRunningTasks(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 2, 0), t0)
	job := mustSubmit(t, s, spec(2, api.Needs{}))
	g := poll(s, a, sec(1))
	b, err := s.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	r := New()
	if err := r.Restore(b); err != nil {
		t.Fatal(err)
	}
	for _, x := range g {
		if got := r.Report(a, done(x, "x"), sec(5)); got != "accepted" {
			t.Fatalf("after restore: %s", got)
		}
	}
	if v, _ := r.Job(job); v.Status != "done" {
		t.Fatal(v.Status)
	}
}

func TestJobViewNamesTheMachineThatRanEachTask(t *testing.T) {
	s := newState()
	id := s.Join(machine("desk", 1, 0), sec(0))
	jid, _ := s.Submit(spec(1, api.Needs{}), "admin", sec(0))
	a := poll(s, id, sec(1))
	if v, _ := s.Job(jid); v.Tasks[0].Node != "desk" {
		t.Fatalf("running task shows %q", v.Tasks[0].Node)
	}
	s.Report(id, done(a[0], "aa"), sec(2))
	if v, _ := s.Job(jid); v.Tasks[0].Node != "desk" {
		t.Fatalf("done task shows %q", v.Tasks[0].Node)
	}
}

func TestFailedTryNamesTheMachine(t *testing.T) {
	s := newState()
	id := s.Join(machine("desk", 1, 0), sec(0))
	jid, _ := s.Submit(spec(1, api.Needs{}), "admin", sec(0))
	a := poll(s, id, sec(1))
	s.Report(id, failed(a[0]), sec(2))
	if v, _ := s.Job(jid); v.Tasks[0].Tries[0].Node != "desk" {
		t.Fatalf("try shows %q", v.Tasks[0].Tries[0].Node)
	}
}

func TestRemovedMachineStaysOut(t *testing.T) {
	s := New()
	now := time.Unix(1000, 0)
	id := s.Join(api.NodeInfo{Cores: 4}, now)
	if err := s.Remove(id, now); err != nil {
		t.Fatal(err)
	}
	if !s.Revoked(id) {
		t.Fatal("removed machine not revoked")
	}
	s.Poll(id, api.PollRequest{Info: api.NodeInfo{Cores: 4}}, now) // a long-poll already in flight
	if len(s.Nodes(now)) != 0 {
		t.Fatal("a poll brought the removed machine back")
	}
	b, _ := s.Snapshot()
	s2 := New()
	if err := s2.Restore(b); err != nil || !s2.Revoked(id) {
		t.Fatalf("revocation lost on restart: %v", err)
	}
}

func TestLearnsMachineSpeedAndPredictsJobs(t *testing.T) {
	s := newState()
	fast := s.Join(machine("fast", 1, 0), sec(0))
	slow := s.Join(machine("slow", 1, 0), sec(0))
	jid, _ := s.Submit(spec(6, api.Needs{}), "admin", sec(0))
	for i := 0; i < 2; i++ {
		af, as := poll(s, fast, sec(1)), poll(s, slow, sec(1))
		rf, rs := done(af[0], "aa"), done(as[0], "bb")
		rf.ElapsedMs, rs.ElapsedMs = 1000, 3000
		s.Report(fast, rf, sec(4))
		s.Report(slow, rs, sec(4))
	}
	var sf, ss float64
	for _, n := range s.Nodes(sec(5)) {
		if n.Info.Name == "fast" {
			sf = n.Speed
		} else {
			ss = n.Speed
		}
	}
	if !(sf > 1 && ss < 1) {
		t.Fatalf("speed fast %.2f slow %.2f", sf, ss)
	}
	v, _ := s.Job(jid)
	if v.CPUMs != 8000 || v.EtaSec <= 0 {
		t.Fatalf("cpu %d eta %d", v.CPUMs, v.EtaSec)
	}
}

func TestSlowMachineLeavesAJobsTailToFasterOnes(t *testing.T) {
	s := newState()
	fast := s.Join(machine("fast", 4, 0), sec(0))
	slow := s.Join(machine("slow", 4, 0), sec(0))
	s.nodes[fast].Speed, s.nodes[slow].Speed = 2, 0.4
	s.Submit(spec(2, api.Needs{}), "admin", sec(0))
	if got := poll(s, slow, sec(1)); len(got) != 0 {
		t.Fatalf("slow machine took %d tail tasks while a faster one had room", len(got))
	}
	s.Submit(spec(12, api.Needs{}), "admin", sec(1))
	if got := poll(s, slow, sec(2)); len(got) == 0 {
		t.Fatal("slow machine idles while a job has more tasks than the fast one can take")
	}
	if got := poll(s, fast, sec(2)); len(got) == 0 {
		t.Fatal("fast machine got nothing")
	}
}

func TestBusyOwnerGetsFewerTasks(t *testing.T) {
	in := machine("pc", 8, 0)
	if got := Slots(in); got != 8 {
		t.Fatalf("idle machine offers %d slots, want 8", got)
	}
	in.OwnerPct = 50
	if got := Slots(in); got != 4 {
		t.Fatalf("owner using half the CPU: %d slots, want 4", got)
	}
	in.OwnerPct = 95
	if got := Slots(in); got != 0 {
		t.Fatalf("owner using the whole machine: %d slots, want 0", got)
	}
}

func TestFindsStragglers(t *testing.T) {
	s := newState()
	a := s.Join(machine("a", 4, 0), sec(0))
	jid, _ := s.Submit(spec(5, api.Needs{}), "admin", sec(0))
	got := poll(s, a, sec(0))
	for _, x := range got[:3] { // three tasks done in 2 s each
		r := done(x, "aa")
		r.ElapsedMs = 2000
		s.Report(a, r, sec(2))
	}
	j := s.byID[jid]
	if slow := s.stragglers(j, sec(4)); len(slow) != 0 {
		t.Fatalf("4 s in, nothing is slow yet: %+v", slow)
	}
	slow := s.stragglers(j, sec(10))
	if len(slow) != 1 || slow[0].Node != "a" || slow[0].Times < 4 {
		t.Fatalf("10 s in, the running task is 5x the usual 2 s: %+v", slow)
	}
}

func TestPhonesOnlyGetPictureStrips(t *testing.T) {
	s := newState()
	phone := s.JoinGuest(api.NodeInfo{Name: "Ana's phone", OS: "phone", Cores: 4, CPUShare: 100, MemMB: 4000}, sec(0))
	if !IsGuest(phone) || IsGuest("n1") {
		t.Fatalf("guest id %q", phone)
	}
	s.Submit(spec(3, api.Needs{}), "admin", sec(0)) // any command: never on a phone
	pic := spec(3, api.Needs{})
	pic.Argv = []string{"{swarm}", "compute", "fractal", "{item}", "3", "300", "200", "100", "1", "{out}"}
	pid, _ := s.Submit(pic, "admin", sec(0))
	got := poll(s, phone, sec(1))
	if len(got) != 3 {
		t.Fatalf("phone got %d tasks, want the 3 strips", len(got))
	}
	for _, a := range got {
		if a.JobID != pid {
			t.Fatalf("phone got a task of job %s", a.JobID)
		}
	}
}
