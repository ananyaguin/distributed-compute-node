// Package hub is the coordinator. state.go is pure logic with an injected clock: no I/O, no timers.
package hub

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"dcn/internal/api"
)

const (
	LeaseTTL            = 30 * time.Second
	OfflineAfter        = 60 * time.Second
	LostGrace           = 5 * time.Second // a task the node stops listing this long after assignment was lost
	MaxFailures         = 3
	MaxLost             = 5
	VerifyWait          = 60 * time.Second
	MaxItems            = 100000
	StrikesToQuarantine = 2
	logKeep             = 4000
)

type Lease struct {
	Node    string    `json:"node"`
	Attempt int       `json:"attempt"`
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"`
}

// Copy is one machine's successful result of a verified task.
type Copy struct {
	Node   string     `json:"node"`
	Key    string     `json:"key"`
	Result api.Result `json:"result"`
}

type Task struct {
	ID       string      `json:"id"`
	Index    int         `json:"index"`
	Item     api.Item    `json:"item"`
	State    string      `json:"state"` // queued, running, done, failed, canceled
	Attempt  int         `json:"attempt"`
	Lease    *Lease      `json:"lease,omitempty"`
	Copies   []Copy      `json:"copies,omitempty"`
	Result   *api.Result `json:"result,omitempty"`
	DoneBy   string      `json:"doneBy,omitempty"` // node whose result was kept
	Tries    []api.Try   `json:"tries,omitempty"`
	Failures int         `json:"failures,omitempty"`
	Lost     int         `json:"lost,omitempty"`
	FailedOn []string    `json:"failedOn,omitempty"`
	Waiting  *time.Time  `json:"waiting,omitempty"` // verified task with nobody left to check it, since
}

type Job struct {
	ID      string      `json:"id"`
	Spec    api.JobSpec `json:"spec"`
	By      string      `json:"by"`
	Status  string      `json:"status"` // running, done, canceled
	Created time.Time   `json:"created"`
	Ended   *time.Time  `json:"ended,omitempty"`
	Tasks   []*Task     `json:"tasks"`
}

type Node struct {
	ID          string       `json:"id"`
	Info        api.NodeInfo `json:"info"`
	Joined      time.Time    `json:"joined"`
	LastSeen    time.Time    `json:"lastSeen"`
	Paused      bool         `json:"paused,omitempty"`
	Strikes     int          `json:"strikes,omitempty"`
	Quarantined bool         `json:"quarantined,omitempty"`
	Done        int          `json:"done,omitempty"`
	Speed       float64      `json:"speed,omitempty"`
}

type State struct {
	sessions map[string]*Session
	revoked  map[string]bool
	sseq     int
	NewID    func() string
	Lease    time.Duration // lease length; LeaseTTL unless a test shortens it
	Rev      int           // bumped when Tick changes something, so the server can wake waiting machines
	seq      int
	nodes    map[string]*Node
	jobs     []*Job
	byID     map[string]*Job
}

func New() *State {
	return &State{NewID: randomID, Lease: LeaseTTL, nodes: map[string]*Node{}, byID: map[string]*Job{}, sessions: map[string]*Session{}}
}

func randomID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return "n" + hex.EncodeToString(b)
}

// ---------- machines ----------

func (s *State) Join(info api.NodeInfo, now time.Time) string {
	id := s.NewID()
	s.nodes[id] = &Node{ID: id, Info: info, Joined: now, LastSeen: now}
	return id
}

// JoinGuest adds a phone. Its ID starts with "ph", so it stays a guest even if the hub forgets it.
func (s *State) JoinGuest(info api.NodeInfo, now time.Time) string {
	id := "ph" + s.NewID()
	s.nodes[id] = &Node{ID: id, Info: info, Joined: now, LastSeen: now}
	return id
}

func IsGuest(id string) bool { return strings.HasPrefix(id, "ph") }

// ForBrowser says whether a phone's browser can run a job's tasks: only SWARM AI's own picture.
func ForBrowser(sp api.JobSpec) bool {
	a := sp.Argv
	return len(a) == 10 && a[0] == "{swarm}" && a[1] == "compute" && a[2] == "fractal" && a[3] == "{item}" && a[9] == "{out}"
}

// canTake says whether machine m could ever run job j's tasks.
func canTake(m *Node, j *Job) bool {
	return fits(m.Info, j.Spec.Needs) && (!IsGuest(m.ID) || ForBrowser(j.Spec))
}

func (s *State) node(id string, now time.Time) *Node {
	n := s.nodes[id]
	if n == nil { // valid token, unknown machine: the hub lost its state (Render restart)
		n = &Node{ID: id, Joined: now}
		s.nodes[id] = n
	}
	return n
}

func (s *State) online(n *Node, now time.Time) bool {
	return now.Sub(n.LastSeen) <= OfflineAfter && !n.Paused && !n.Quarantined
}

// Slots is how many CPU cores a machine gives to tasks right now.
func Slots(info api.NodeInfo) int {
	if info.OwnerPct <= 0 {
		return Offered(info)
	}
	// The owner comes first: cores their own programs use are not given out.
	return max(0, min(Offered(info), info.Cores*(100-info.OwnerPct)/100))
}

// Offered is how many tasks a machine takes when its owner is not using it.
func Offered(info api.NodeInfo) int {
	share := info.CPUShare
	if share <= 0 || share > 100 {
		share = 100
	}
	return max(1, info.Cores*share/100)
}

func cpusOf(n api.Needs) int { return max(1, n.CPUs) }

// fits says whether a machine could ever run tasks with these needs.
func fits(info api.NodeInfo, need api.Needs) bool {
	for _, t := range need.Tools {
		if _, ok := info.Tools[t]; !ok {
			return false
		}
	}
	if need.GPU && len(info.GPUs) == 0 {
		return false
	}
	if need.MemMB > 0 && need.MemMB > info.MemMB*8/10 {
		return false
	}
	return cpusOf(need) <= Slots(info)
}

func (s *State) SetPaused(id string, paused bool) error {
	n := s.nodes[id]
	if n == nil {
		return errors.New("no such machine")
	}
	n.Paused = paused
	return nil
}

// Remove forgets a machine; its tasks go back to the queue.
func (s *State) Remove(id string, now time.Time) error {
	if s.nodes[id] == nil {
		return errors.New("no such machine")
	}
	s.eachLeased(id, func(t *Task, _ *Job) { s.lose(t, now, "machine removed") })
	delete(s.nodes, id)
	if s.revoked == nil {
		s.revoked = map[string]bool{}
	}
	s.revoked[id] = true // its token stays valid, so remember to refuse it
	return nil
}

// Revoked says whether a machine was removed; its token is refused from then on.
func (s *State) Revoked(id string) bool { return s.revoked[id] }

func (s *State) strike(id string, now time.Time) {
	n := s.nodes[id]
	if n == nil || n.Quarantined {
		return
	}
	n.Strikes++
	if n.Strikes >= StrikesToQuarantine {
		n.Quarantined = true
		s.eachLeased(id, func(t *Task, _ *Job) { s.lose(t, now, "machine quarantined") })
	}
}

// ---------- jobs ----------

var hexSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)

func checkFiles(fs []api.File) error {
	for _, f := range fs {
		if !api.SafeName(f.Name) {
			return fmt.Errorf("file name %q is not allowed", f.Name)
		}
		if !hexSHA.MatchString(f.SHA) {
			return fmt.Errorf("file %q has no valid checksum", f.Name)
		}
	}
	return nil
}

func (s *State) Submit(sp api.JobSpec, by string, now time.Time) (string, error) {
	switch {
	case len(sp.Argv) == 0 || sp.Argv[0] == "":
		return "", errors.New("the command is empty")
	case len(sp.Items) == 0:
		return "", errors.New("the job has no items to run")
	case len(sp.Items) > MaxItems:
		return "", fmt.Errorf("at most %d items per job", MaxItems)
	}
	if err := checkFiles(sp.Shared); err != nil {
		return "", err
	}
	seen := map[string]bool{}
	for _, it := range sp.Items {
		if !api.SafeName(it.ID) || seen[it.ID] {
			return "", fmt.Errorf("item id %q is missing, repeated or not allowed", it.ID)
		}
		seen[it.ID] = true
		if err := checkFiles(it.Files); err != nil {
			return "", err
		}
	}
	if sp.Name == "" {
		sp.Name = "job"
	}
	s.seq++
	j := &Job{ID: "j" + strconv.Itoa(s.seq), Spec: sp, By: by, Status: "running", Created: now}
	for i, it := range sp.Items {
		j.Tasks = append(j.Tasks, &Task{ID: fmt.Sprintf("%s.%d", j.ID, i), Index: i, Item: it, State: "queued"})
	}
	s.jobs = append(s.jobs, j)
	s.byID[j.ID] = j
	return j.ID, nil
}

func (s *State) Cancel(id string, now time.Time) error {
	j := s.byID[id]
	if j == nil {
		return errors.New("no such job")
	}
	if j.Status != "running" {
		return nil
	}
	for _, t := range j.Tasks {
		if t.State == "queued" || t.State == "running" {
			t.State, t.Lease = "canceled", nil
		}
	}
	j.Status, j.Ended = "canceled", &now
	return nil
}

// Delete forgets a finished job.
func (s *State) Delete(id string) error {
	j := s.byID[id]
	if j == nil {
		return errors.New("no such job")
	}
	if j.Status == "running" {
		return errors.New("cancel the job first")
	}
	delete(s.byID, id)
	for i, x := range s.jobs {
		if x == j {
			s.jobs = append(s.jobs[:i], s.jobs[i+1:]...)
			break
		}
	}
	return nil
}

func (s *State) task(id string) (*Task, *Job) {
	jid, idx, ok := strings.Cut(id, ".")
	j := s.byID[jid]
	i, err := strconv.Atoi(idx)
	if !ok || j == nil || err != nil || i < 0 || i >= len(j.Tasks) {
		return nil, nil
	}
	return j.Tasks[i], j
}

func (s *State) eachLeased(node string, f func(*Task, *Job)) {
	for _, j := range s.jobs {
		if j.Status != "running" {
			continue
		}
		for _, t := range j.Tasks {
			if t.Lease != nil && t.Lease.Node == node {
				f(t, j)
			}
		}
	}
}

func (s *State) lose(t *Task, now time.Time, why string) {
	t.Tries = append(t.Tries, api.Try{Node: t.Lease.Node, Attempt: t.Lease.Attempt, Error: why, At: now})
	t.Lease = nil
	t.Lost++
	s.Rev++
	t.State = "queued"
	if t.Lost >= MaxLost {
		t.State = "failed"
	}
}

func (s *State) finish(j *Job, now time.Time) {
	if j.Status != "running" {
		return
	}
	for _, t := range j.Tasks {
		if t.State == "queued" || t.State == "running" {
			return
		}
	}
	j.Status, j.Ended = "done", &now
}

// ---------- the work loop ----------

// Poll is a machine's heartbeat: it renews the leases it still holds, returns what it must abort,
// and gives it new tasks that fit its free capacity.
func (s *State) Poll(id string, req api.PollRequest, now time.Time) api.PollResponse {
	if s.revoked[id] { // removed while this poll waited
		return api.PollResponse{}
	}
	n := s.node(id, now)
	n.LastSeen = now
	if !IsGuest(id) { // a phone keeps what it said when it joined: it cannot claim more cores or tools
		n.Info = req.Info
	}
	var resp api.PollResponse
	listed := map[string]bool{}
	for _, r := range req.Running {
		listed[r.TaskID] = true
		t, _ := s.task(r.TaskID)
		if t != nil && t.Lease != nil && t.Lease.Node == id && t.Lease.Attempt == r.Attempt {
			t.Lease.Until = now.Add(s.Lease)
		} else {
			resp.Abort = append(resp.Abort, r.TaskID)
		}
	}
	sort.Strings(resp.Abort)
	s.eachLeased(id, func(t *Task, _ *Job) {
		if !listed[t.ID] && now.Sub(t.Lease.Since) > LostGrace {
			s.lose(t, now, "the machine no longer had it (restarted?)")
		}
	})
	s.pollSessions(n, req.Sessions, &resp)
	resp.Paused = n.Paused
	if n.Paused || n.Quarantined || req.Paused {
		return resp
	}
	resp.Tasks = s.assign(n, now)
	return resp
}

func (s *State) assign(n *Node, now time.Time) []api.Assignment {
	freeCPU, freeGPU, freeMem := Slots(n.Info), len(n.Info.GPUs), n.Info.MemMB*8/10
	s.eachLeased(n.ID, func(_ *Task, j *Job) {
		freeCPU -= cpusOf(j.Spec.Needs)
		freeMem -= j.Spec.Needs.MemMB
		if j.Spec.Needs.GPU {
			freeGPU--
		}
	})
	var out []api.Assignment
	for freeCPU > 0 {
		t, j := s.pick(n, freeCPU, freeGPU, freeMem, now)
		if t == nil {
			break
		}
		need := j.Spec.Needs
		freeCPU -= cpusOf(need)
		freeMem -= need.MemMB
		if need.GPU {
			freeGPU--
		}
		t.Attempt++
		t.State = "running"
		t.Waiting = nil
		t.Lease = &Lease{Node: n.ID, Attempt: t.Attempt, Since: now, Until: now.Add(s.Lease)}
		out = append(out, api.Assignment{TaskID: t.ID, JobID: j.ID, Attempt: t.Attempt, Argv: j.Spec.Argv, Shell: j.Spec.Shell,
			Needs: need, Item: t.Item, Shared: j.Spec.Shared, TimeoutSec: j.Spec.TimeoutSec})
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func copiedBy(t *Task, node string) bool {
	for _, c := range t.Copies {
		if c.Node == node {
			return true
		}
	}
	return false
}

// pick returns the next task for a machine. Jobs share machines fairly: the job with the fewest
// running tasks goes first, then the oldest.
func (s *State) pick(n *Node, freeCPU, freeGPU, freeMem int, now time.Time) (*Task, *Job) {
	type cand struct {
		j       *Job
		running int
	}
	var cs []cand
	for _, j := range s.jobs {
		need := j.Spec.Needs
		if j.Status != "running" || !canTake(n, j) || cpusOf(need) > freeCPU || (need.GPU && freeGPU < 1) || (need.MemMB > 0 && need.MemMB > freeMem) {
			continue
		}
		r := 0
		for _, t := range j.Tasks {
			if t.State == "running" {
				r++
			}
		}
		cs = append(cs, cand{j, r})
	}
	sort.SliceStable(cs, func(a, b int) bool { return cs[a].running < cs[b].running })
	for _, c := range cs {
		if s.leaveTail(n, c.j, now) {
			continue
		}
		for _, t := range c.j.Tasks {
			if t.State != "queued" || copiedBy(t, n.ID) {
				continue
			}
			if contains(t.FailedOn, n.ID) && s.someoneElse(t, c.j, n.ID, now) {
				continue
			}
			return t, c.j
		}
	}
	return nil, nil
}

// leaveTail says whether a slow machine should leave a job's last tasks to faster ones: it learned
// to run at under half the speed of the fastest machine that fits the job, and the machines at
// least that fast have free room for every task still queued. Taking them would only make the
// job end later, waiting on the slow machine.
func (s *State) leaveTail(n *Node, j *Job, now time.Time) bool {
	if n.Speed <= 0 {
		return false
	}
	var fastest float64
	for _, m := range s.nodes {
		if s.online(m, now) && canTake(m, j) {
			fastest = max(fastest, m.Speed)
		}
	}
	if n.Speed >= fastest/2 {
		return false
	}
	queued := 0
	for _, t := range j.Tasks {
		if t.State == "queued" {
			queued++
		}
	}
	room := 0
	for id, m := range s.nodes {
		if id == n.ID || !s.online(m, now) || !canTake(m, j) || (m.Speed > 0 && m.Speed < fastest/2) {
			continue
		}
		free := Slots(m.Info)
		s.eachLeased(id, func(_ *Task, lj *Job) { free -= cpusOf(lj.Spec.Needs) })
		room += max(0, free) / cpusOf(j.Spec.Needs)
	}
	return queued <= room
}

// someoneElse says whether another online machine could take the task without having failed it
// or already produced a copy of it.
func (s *State) someoneElse(t *Task, j *Job, except string, now time.Time) bool {
	for id, m := range s.nodes {
		if id != except && s.online(m, now) && canTake(m, j) && !contains(t.FailedOn, id) && !copiedBy(t, id) {
			return true
		}
	}
	return false
}

func outputsKey(fs []api.File) string {
	ks := make([]string, len(fs))
	for i, f := range fs {
		ks[i] = f.Name + "=" + f.SHA
	}
	sort.Strings(ks)
	return strings.Join(ks, ";")
}

func tail(s string) string {
	if len(s) > logKeep {
		return s[len(s)-logKeep:]
	}
	return s
}

// Report records a machine's result. Results for an old attempt, or from a machine that no longer
// holds the task, are "stale" and change nothing: each task commits exactly once.
func (s *State) Report(id string, r api.Result, now time.Time) string {
	t, j := s.task(r.TaskID)
	if t == nil || t.Lease == nil || t.Lease.Node != id || t.Lease.Attempt != r.Attempt {
		return "stale"
	}
	t.Lease = nil
	n := s.node(id, now)
	t.Tries = append(t.Tries, api.Try{Node: id, Attempt: r.Attempt, ExitCode: r.ExitCode, Error: r.Error, Log: tail(r.Log), At: now})
	switch {
	case !r.OK():
		t.Failures++
		if !contains(t.FailedOn, id) {
			t.FailedOn = append(t.FailedOn, id)
		}
		t.State = "queued"
		if t.Failures >= MaxFailures {
			t.State, t.Result = "failed", &r
		}
	case !j.Spec.Verify:
		learn(n, j, r.ElapsedMs)
		n.Done++
		t.State, t.Result, t.DoneBy = "done", &r, id
	default:
		learn(n, j, r.ElapsedMs)
		n.Done++
		t.Copies = append(t.Copies, Copy{Node: id, Key: outputsKey(r.Outputs), Result: r})
		s.settle(t, now)
	}
	s.finish(j, now)
	return "accepted"
}

// settle decides a verified task: two identical copies win; the odd ones out get a strike.
func (s *State) settle(t *Task, now time.Time) {
	votes := map[string]int{}
	for _, c := range t.Copies {
		votes[c.Key]++
	}
	for _, c := range t.Copies {
		if votes[c.Key] >= 2 {
			r := c.Result
			t.State, t.Result, t.DoneBy = "done", &r, c.Node
			for _, o := range t.Copies {
				if o.Key != c.Key {
					s.strike(o.Node, now)
				}
			}
			return
		}
	}
	t.State = "queued"
	if len(t.Copies) >= 3 {
		t.State = "failed"
		t.Tries = append(t.Tries, api.Try{Error: "three machines gave three different results", At: now})
	}
}

// Tick expires leases and settles verified tasks nobody is left to check.
func (s *State) Tick(now time.Time) {
	s.tickSessions(now)
	for _, j := range s.jobs {
		if j.Status != "running" {
			continue
		}
		for _, t := range j.Tasks {
			if t.Lease != nil && now.After(t.Lease.Until) {
				s.lose(t, now, "lost contact with the machine")
			}
			if t.State != "queued" || len(t.Copies) == 0 {
				continue
			}
			if s.someoneElse(t, j, "", now) {
				t.Waiting = nil
				continue
			}
			if t.Waiting == nil {
				t.Waiting = &now
				continue
			}
			if now.Sub(*t.Waiting) < VerifyWait {
				continue
			}
			s.Rev++
			if len(t.Copies) == 1 {
				r := t.Copies[0].Result
				t.State, t.Result = "done", &r
				t.Tries = append(t.Tries, api.Try{Error: "no second machine was online to check this result", At: now})
			} else {
				t.State = "failed"
				t.Tries = append(t.Tries, api.Try{Error: "two machines disagree and no third machine is online to decide", At: now})
			}
		}
		s.finish(j, now)
	}
}

// Resume gives every running task a fresh lease after the hub restarts, so machines have time to
// reconnect before their work is handed to someone else.
func (s *State) Resume(now time.Time) {
	for _, j := range s.jobs {
		for _, t := range j.Tasks {
			if t.Lease != nil {
				t.Lease.Until = now.Add(s.Lease)
				t.Lease.Since = now
			}
		}
	}
	for _, n := range s.nodes {
		n.LastSeen = now
	}
}

// ---------- views ----------

func viewState(t *Task) string {
	if t.State == "queued" && len(t.Copies) > 0 {
		return "verifying"
	}
	return t.State
}

func (s *State) view(j *Job, withTasks bool) api.JobView {
	v := api.JobView{ID: j.ID, Name: j.Spec.Name, Preset: j.Spec.Preset, Status: j.Status, By: j.By, Created: j.Created, Ended: j.Ended,
		Total: len(j.Tasks), Counts: map[string]int{}, Spec: j.Spec}
	v.Spec.Items = nil
	end := time.Now()
	if j.Ended != nil {
		end = *j.Ended
	}
	v.WallMs = end.Sub(j.Created).Milliseconds()
	finished := 0
	for _, t := range j.Tasks {
		st := viewState(t)
		v.Counts[st]++
		if st == "done" && t.Result != nil {
			v.CPUMs += t.Result.ElapsedMs
			finished++
		}
		if withTasks {
			tv := api.TaskView{ID: t.ID, Index: t.Index, Item: t.Item, State: st, Attempt: t.Attempt, Result: t.Result, Copies: len(t.Copies)}
			for _, tr := range t.Tries {
				tr.Node = s.nameOf(tr.Node)
				tv.Tries = append(tv.Tries, tr)
			}
			if t.Lease != nil {
				tv.Node, tv.NodeID = s.nameOf(t.Lease.Node), t.Lease.Node
			} else if t.DoneBy != "" {
				tv.Node, tv.NodeID = s.nameOf(t.DoneBy), t.DoneBy
			}
			v.Tasks = append(v.Tasks, tv)
		}
	}
	if left := v.Total - v.Counts["done"] - v.Counts["failed"] - v.Counts["canceled"]; finished > 0 && left > 0 && j.Ended == nil {
		v.EtaSec = int(int64(left)*(v.CPUMs/int64(finished))/int64(max(1, v.Counts["running"]))/1000) + 1
	}
	if j.Ended == nil {
		v.Slow = s.stragglers(j, end)
	}
	return v
}

// stragglers lists running tasks that have taken over three times the job's usual task time (and
// over five seconds), once three tasks have finished to learn what usual is.
func (s *State) stragglers(j *Job, now time.Time) []api.Straggler {
	var sum, n int64
	for _, t := range j.Tasks {
		if t.State == "done" && t.Result != nil {
			sum, n = sum+t.Result.ElapsedMs, n+1
		}
	}
	if n < 3 || sum == 0 {
		return nil
	}
	usual := float64(sum) / float64(n)
	var out []api.Straggler
	for _, t := range j.Tasks {
		if t.State != "running" || t.Lease == nil {
			continue
		}
		ms := float64(now.Sub(t.Lease.Since).Milliseconds())
		if ms > 3*usual && ms > 5000 {
			out = append(out, api.Straggler{Item: t.Item.ID, Node: s.nameOf(t.Lease.Node), Sec: int(ms / 1000), Times: ms / usual})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Times > out[b].Times })
	return out[:min(len(out), 5)]
}

// learn updates a machine's speed: how much faster than the job's average its task ran, smoothed
// over its tasks (exponential moving average, newest weighs 0.3).
func learn(n *Node, j *Job, ms int64) {
	var sum, cnt int64
	for _, t := range j.Tasks {
		if t.State == "done" && t.Result != nil && t.Result.ElapsedMs > 0 {
			sum, cnt = sum+t.Result.ElapsedMs, cnt+1
		}
	}
	if cnt == 0 || ms <= 0 {
		return
	}
	r := float64(sum) / float64(cnt) / float64(ms)
	if n.Speed == 0 {
		n.Speed = r
	} else {
		n.Speed = 0.7*n.Speed + 0.3*r
	}
}

func (s *State) nameOf(id string) string {
	if n := s.nodes[id]; n != nil && n.Info.Name != "" {
		return n.Info.Name
	}
	return id
}

func (s *State) Job(id string) (api.JobView, bool) {
	j := s.byID[id]
	if j == nil {
		return api.JobView{}, false
	}
	return s.view(j, true), true
}

// Jobs lists jobs, newest first, without their tasks.
func (s *State) Jobs() []api.JobView {
	out := make([]api.JobView, 0, len(s.jobs))
	for i := len(s.jobs) - 1; i >= 0; i-- {
		out = append(out, s.view(s.jobs[i], false))
	}
	return out
}

func (s *State) Nodes(now time.Time) []api.NodeView {
	out := []api.NodeView{}
	for _, n := range s.nodes {
		v := api.NodeView{ID: n.ID, Info: n.Info, Done: n.Done, Strikes: n.Strikes, LastSeen: n.LastSeen, Speed: n.Speed, Guest: IsGuest(n.ID)}
		switch {
		case n.Quarantined:
			v.State = "quarantined"
		case n.Paused:
			v.State = "paused"
		case now.Sub(n.LastSeen) > OfflineAfter:
			v.State = "offline"
		default:
			v.State = "online"
		}
		s.eachLeased(n.ID, func(*Task, *Job) { v.Running++ })
		out = append(out, v)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Info.Name+out[a].ID < out[b].Info.Name+out[b].ID })
	return out
}

// ---------- persistence ----------

type snapshot struct {
	Seq     int      `json:"seq"`
	Nodes   []*Node  `json:"nodes"`
	Jobs    []*Job   `json:"jobs"`
	Revoked []string `json:"revoked,omitempty"`
}

func (s *State) Snapshot() ([]byte, error) {
	sn := snapshot{Seq: s.seq, Jobs: s.jobs}
	for _, n := range s.nodes {
		sn.Nodes = append(sn.Nodes, n)
	}
	sort.Slice(sn.Nodes, func(a, b int) bool { return sn.Nodes[a].ID < sn.Nodes[b].ID })
	for id := range s.revoked {
		sn.Revoked = append(sn.Revoked, id)
	}
	sort.Strings(sn.Revoked)
	return json.Marshal(sn)
}

func (s *State) Restore(b []byte) error {
	var sn snapshot
	if err := json.Unmarshal(b, &sn); err != nil {
		return err
	}
	s.seq, s.jobs, s.nodes, s.byID = sn.Seq, sn.Jobs, map[string]*Node{}, map[string]*Job{}
	for _, n := range sn.Nodes {
		s.nodes[n.ID] = n
	}
	for _, j := range sn.Jobs {
		s.byID[j.ID] = j
	}
	s.revoked = map[string]bool{}
	for _, id := range sn.Revoked {
		s.revoked[id] = true
	}
	return nil
}
