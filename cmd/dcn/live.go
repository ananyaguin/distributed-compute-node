package main

import (
	"slices"
	"strings"
	"sync"
	"time"

	"dcn/internal/api"
	"dcn/internal/client"
	"dcn/internal/hub"
)

// liveNode is what this machine is doing for the group right now, for the app window.
type liveNode struct {
	mu      sync.Mutex
	info    api.NodeInfo
	tasks   map[string]liveTask
	done    int
	failed  int
	busyMs  int64
	history []int // CPU percent, one sample per report
	peers   *peerCache
	id      string // this machine's ID in the group
}

type liveTask struct {
	Job   string    `json:"job"`
	Item  string    `json:"item"`
	Since time.Time `json:"since"`
}

type liveView struct {
	CPU     int        `json:"cpu"`
	Owner   int        `json:"owner"`
	MemMB   int        `json:"memMB"`
	FreeMB  int        `json:"freeMB"`
	Cores   int        `json:"cores"`
	Slots   int        `json:"slots"`
	GPU     string     `json:"gpu,omitempty"`
	Running []liveTask `json:"running"`
	Done    int        `json:"done"`
	Failed  int        `json:"failed"`
	BusySec int64      `json:"busySec"`
	History []int      `json:"history"`
	Swarm   []peer     `json:"swarm"`
	Me      string     `json:"me"` // this machine's ID in Swarm
}

// peer is another machine of the group, as this one sees it.
type peer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	CPU     int    `json:"cpu"`
	Owner   int    `json:"owner"` // the owner's share of the CPU, as the hub sees it
	Running int    `json:"running"`
	Slots   int    `json:"slots"`
	Done    int    `json:"done"`
}

func newLive(a access) *liveNode {
	id := "" // node tokens are n.<id>.<mac>
	if f := strings.Split(a.Token, "."); len(f) == 3 && f[0] == "n" {
		id = f[1]
	}
	return &liveNode{id: id, tasks: map[string]liveTask{}, peers: &peerCache{c: client.New(a.URLs, a.Fingerprint, a.Token)}}
}

func (l *liveNode) setInfo(in api.NodeInfo) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.info = in
	l.history = append(l.history, max(0, in.CPUPct))
	if n := len(l.history); n > 60 {
		l.history = l.history[n-60:]
	}
}

func (l *liveNode) task(a api.Assignment, res *api.Result) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if res == nil {
		l.tasks[a.TaskID] = liveTask{Job: a.JobID, Item: a.Item.ID, Since: time.Now()}
		return
	}
	delete(l.tasks, a.TaskID)
	l.busyMs += res.ElapsedMs
	if res.ExitCode == 0 && res.Error == "" {
		l.done++
	} else {
		l.failed++
	}
}

func (l *liveNode) view() *liveView {
	if l == nil {
		return nil
	}
	swarm := l.peers.get()
	l.mu.Lock()
	defer l.mu.Unlock()
	info := l.info // read before the worker works out the owner's share: take that from the hub
	for _, p := range swarm {
		if p.ID == l.id {
			info.OwnerPct = p.Owner
		}
	}
	v := &liveView{CPU: max(0, info.CPUPct), Owner: info.OwnerPct, MemMB: info.MemMB, FreeMB: info.FreeMemMB, Cores: info.Cores,
		Slots: hub.Slots(info), Done: l.done, Failed: l.failed, BusySec: l.busyMs / 1000, History: slices.Clone(l.history), Running: []liveTask{}, Swarm: swarm, Me: l.id}
	if len(l.info.GPUs) > 0 {
		v.GPU = l.info.GPUs[0].Name
	}
	for _, t := range l.tasks {
		v.Running = append(v.Running, t)
	}
	slices.SortFunc(v.Running, func(a, b liveTask) int { return a.Since.Compare(b.Since) })
	return v
}

// peerCache asks the hub for the group's machines at most every two seconds.
type peerCache struct {
	c    *client.Client
	mu   sync.Mutex
	at   time.Time
	list []peer
}

func (p *peerCache) get() []peer {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.at) < 2*time.Second {
		return p.list
	}
	p.at = time.Now()
	ns, err := p.c.Nodes()
	if err != nil {
		return p.list
	}
	p.list = p.list[:0]
	for _, n := range ns {
		p.list = append(p.list, peer{ID: n.ID, Name: n.Info.Name, State: n.State, CPU: max(0, n.Info.CPUPct), Owner: n.Info.OwnerPct, Running: n.Running, Slots: hub.Slots(n.Info), Done: n.Done})
	}
	return slices.Clone(p.list)
}
