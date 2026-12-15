// Package node is the worker: it long-polls the hub, runs tasks in the sandbox and reports results.
package node

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"dcn/internal/api"
	"dcn/internal/blob"
	"dcn/internal/client"
	"dcn/internal/sandbox"
	"dcn/internal/tunnel"
)

type Config struct {
	Dir         string
	HubURLs     []string
	Fingerprint string
	Token       string
	Info        func() api.NodeInfo
	Exec        func(context.Context, sandbox.Spec) (int, error)
	Paused      func() bool // paused on this machine (battery, `dcn pause`)
	RetryEvery  time.Duration
	PollWait    time.Duration
	Logf        func(format string, a ...any)
	OnClient    func(*client.Client)                                // lets LAN discovery update the hub address
	StartApp    func(ctx context.Context, app string) (*App, error) // remote apps; nil = none
	Tunnel      *tunnel.Server
	OnTask      func(a api.Assignment, res *api.Result) // a task started (res nil) or finished
}

type running struct {
	a       api.Assignment
	cancel  context.CancelFunc
	aborted bool
}

type worker struct {
	cfg   Config
	c     *client.Client
	cache blob.Store
	mu    sync.Mutex
	runs  map[string]*running
	sess  map[string]*session
	wg    sync.WaitGroup
}

// Run works for the hub until ctx ends. Tasks still running then are killed and not reported, like
// a machine that was switched off: the hub gives them to someone else when their lease runs out.
func Run(ctx context.Context, cfg Config) error {
	if cfg.RetryEvery == 0 {
		cfg.RetryEvery = 3 * time.Second
	}
	if cfg.PollWait == 0 {
		cfg.PollWait = 3 * time.Second // also how often the hub hears this machine's CPU use
	}
	if cfg.Exec == nil {
		cfg.Exec = sandbox.Run
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	w := &worker{cfg: cfg, c: client.New(cfg.HubURLs, cfg.Fingerprint, cfg.Token), cache: blob.Store{Dir: filepath.Join(cfg.Dir, "cache")}, runs: map[string]*running{}, sess: map[string]*session{}}
	if cfg.OnClient != nil {
		cfg.OnClient(w.c)
	}
	os.RemoveAll(filepath.Join(cfg.Dir, "tasks")) // left over from a crash
	connected := false
	owner := 0
	for ctx.Err() == nil {
		req := api.PollRequest{Info: cfg.Info(), Running: w.held(), Sessions: w.sessionStatuses()}
		owner = steady(owner, ownerLoad(req.Info.CPUPct, req.Info.Cores, len(req.Running)))
		req.Info.OwnerPct = owner
		if cfg.Paused != nil {
			req.Paused = cfg.Paused()
		}
		wait := cfg.PollWait
		if !connected {
			wait = 0 // answer at once, so the machine shows as connected right away
		}
		resp, err := w.c.PollCtx(ctx, req, wait)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if connected {
				cfg.Logf("lost the hub: %v", err)
			}
			connected = false
			sleep(ctx, cfg.RetryEvery)
			continue
		}
		if !connected {
			cfg.Logf("connected to the hub at %s", w.c.URL())
			connected = true
		}
		w.forgetEnded(req.Sessions)
		for _, id := range resp.Abort {
			w.abort(id)
		}
		for _, id := range resp.End {
			w.endSession(id)
		}
		for _, st := range resp.Sessions {
			w.startSession(ctx, st)
		}
		for _, r := range resp.Relays {
			w.relay(ctx, r)
		}
		for _, a := range resp.Tasks {
			w.start(ctx, a)
		}
	}
	w.wg.Wait()
	return nil
}

// ownerLoad estimates how much of the CPU the owner's own programs use: the machine's use minus
// one core for each swarm task.
// ponytail: assumes each task keeps one core busy; measure the tasks' own CPU time if multi-core
// tasks make machines back off too much.
func ownerLoad(cpuPct, cores, tasks int) int {
	if cpuPct < 0 || cores <= 0 {
		return 0
	}
	return max(0, min(100, cpuPct-tasks*100/cores))
}

// steady smooths the owner's load over a few reports and ignores the small changes that come
// from measuring, so a machine is not taken back and forth.
func steady(prev, now int) int {
	v := (prev + now + 1) / 2
	if v < 15 {
		return 0
	}
	return v
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (w *worker) held() []api.Running {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := []api.Running{}
	for _, r := range w.runs {
		out = append(out, api.Running{TaskID: r.a.TaskID, Attempt: r.a.Attempt})
	}
	return out
}

func (w *worker) abort(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if r := w.runs[id]; r != nil {
		r.aborted = true
		r.cancel()
	}
}

func (w *worker) start(parent context.Context, a api.Assignment) {
	ctx, cancel := context.WithCancel(parent)
	r := &running{a: a, cancel: cancel}
	w.mu.Lock()
	if old := w.runs[a.TaskID]; old != nil {
		old.aborted = true
		old.cancel()
	}
	w.runs[a.TaskID] = r
	w.mu.Unlock()
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer cancel()
		w.cfg.Logf("task %s (%s) started", a.TaskID, a.Item.ID)
		if w.cfg.OnTask != nil {
			w.cfg.OnTask(a, nil)
		}
		res := w.execute(ctx, a)
		if w.cfg.OnTask != nil {
			w.cfg.OnTask(a, &res)
		}
		w.mu.Lock()
		aborted := r.aborted
		w.mu.Unlock()
		if !aborted && parent.Err() == nil {
			w.cfg.Logf("task %s finished: exit %d %s", a.TaskID, res.ExitCode, res.Error)
			w.report(parent, res) // still listed in polls meanwhile, so the hub keeps its lease
		}
		w.mu.Lock()
		if w.runs[a.TaskID] == r {
			delete(w.runs, a.TaskID)
		}
		w.mu.Unlock()
	}()
}

// report retries until the hub answers: a result is worth keeping through a short hub outage.
func (w *worker) report(ctx context.Context, res api.Result) {
	deadline := time.Now().Add(10 * time.Minute)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		_, err := w.c.ReportCtx(ctx, res)
		var ae *client.APIError
		if err == nil || errors.As(err, &ae) {
			return
		}
		sleep(ctx, w.cfg.RetryEvery)
	}
}

// ring keeps the last part of a task's output.
type ring struct {
	mu  sync.Mutex
	buf []byte
}

const ringMax = 64 << 10

func (r *ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > ringMax {
		r.buf = append([]byte(nil), r.buf[len(r.buf)-ringMax:]...)
	}
	return len(p), nil
}

func (r *ring) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.buf)
}

func (w *worker) execute(ctx context.Context, a api.Assignment) api.Result {
	res := api.Result{TaskID: a.TaskID, Attempt: a.Attempt}
	start := time.Now()
	dir := filepath.Join(w.cfg.Dir, "tasks", fmt.Sprintf("%s-%d", a.TaskID, a.Attempt))
	os.RemoveAll(dir)
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		res.ExitCode, res.Error = -1, err.Error()
		return res
	}
	for _, f := range append(append([]api.File{}, a.Shared...), a.Item.Files...) {
		if !api.SafeName(f.Name) {
			res.ExitCode, res.Error = -1, fmt.Sprintf("unsafe input name %q", f.Name)
			return res
		}
		if err := w.c.Fetch(ctx, f.SHA, w.cache); err != nil {
			res.ExitCode, res.Error = -1, fmt.Sprintf("downloading %s: %v", f.Name, err)
			return res
		}
		if err := w.cache.CopyOut(f.SHA, filepath.Join(dir, f.Name)); err != nil {
			res.ExitCode, res.Error = -1, err.Error()
			return res
		}
	}
	argv := Expand(a.Argv, a.Item, dir, a.Shell, runtime.GOOS)
	timeout := 24 * time.Hour
	if a.TimeoutSec > 0 {
		timeout = time.Duration(a.TimeoutSec) * time.Second
	}
	var log ring
	code, err := w.cfg.Exec(ctx, sandbox.Spec{Argv: argv, Dir: dir, Net: a.Needs.Net, MemMB: a.Needs.MemMB, Timeout: timeout, Stdout: &log, Env: gpuEnv(a)})
	res.ExitCode, res.Log, res.ElapsedMs = code, log.String(), time.Since(start).Milliseconds()
	if err != nil {
		res.Error = err.Error()
	}
	if ctx.Err() != nil || !res.OK() {
		return res
	}
	outs, err := w.upload(ctx, filepath.Join(dir, "out"))
	if err != nil {
		res.Error = "uploading results: " + err.Error()
	}
	res.Outputs = outs
	return res
}

func gpuEnv(a api.Assignment) []string {
	// imagegen (AI pictures) uses the GPU if there is one and queues for it itself
	if !a.Needs.GPU && !slices.Contains(a.Needs.Tools, "imagegen") {
		return []string{"CUDA_VISIBLE_DEVICES="} // keep CPU tasks off the GPU
	}
	return nil
}

func (w *worker) upload(ctx context.Context, out string) ([]api.File, error) {
	var files []api.File
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, _ := filepath.Rel(out, p)
		name := filepath.ToSlash(rel)
		if !api.SafeRel(name) {
			return nil // hidden or odd names are not results
		}
		if len(files) >= 10000 {
			return fmt.Errorf("more than 10000 result files")
		}
		f, err := w.c.Upload(ctx, p, name)
		if err != nil {
			return err
		}
		files = append(files, f)
		return nil
	})
	return files, err
}

// Expand fills the placeholders of a command for one item. Without a shell every argument stays one
// argument whatever the item contains; with a shell, values are quoted for it.
// self is this program: tasks may run it as {swarm}, for work built into SWARM AI.
var self, _ = os.Executable()

func Expand(argv []string, it api.Item, dir string, shell bool, goos string) []string {
	file, name := "", it.ID
	if len(it.Files) > 0 {
		file = filepath.Join(dir, it.Files[0].Name)
		name = strings.TrimSuffix(it.Files[0].Name, filepath.Ext(it.Files[0].Name))
	}
	q := func(s string) string { return s }
	if shell {
		q = func(s string) string { return quote(s, goos) }
	}
	// one pass, so an item value that itself contains "{out}" is not expanded again
	first, last, ok := strings.Cut(it.Value, "-") // a chunk of a range, e.g. frames 11-20
	if !ok {
		last = first
	}
	sub := strings.NewReplacer("{first}", q(first), "{last}", q(last), "{item}", q(it.Value), "{id}", q(it.ID), "{file}", q(file), "{name}", q(name),
		"{out}", q(filepath.Join(dir, "out")), "{dir}", q(dir), "{swarm}", q(self)).Replace
	if !shell {
		out := make([]string, len(argv))
		for i, a := range argv {
			out[i] = sub(a)
		}
		return out
	}
	line := sub(strings.Join(argv, " "))
	if goos == "windows" {
		return []string{"cmd", "/C", line}
	}
	return []string{"sh", "-c", line}
}

func quote(s, goos string) string {
	if goos == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
