package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"dcn/internal/api"
	"dcn/internal/hub"
	"dcn/internal/presets"
)

const runUsage = `usage: swarm run [flags] -- <command> [args]

Runs <command> once per item, spread over the cluster's machines. Items come from one of
--files, --range or --values. In the command these placeholders are filled in per item:
  {item}  the item (a number, a value, or the file's name)
  {file}  the item's input file, copied next to the task
  {name}  the file name without extension
  {out}   folder for results: everything written here comes back to you
  {dir}   the task's folder
The command runs without a shell, so values stay single arguments; use --shell for pipes.

Example: swarm run --files 'scans/*.png' --needs tesseract -- tesseract {file} {out}/{name}

Flags:
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// pending is an item before its file is uploaded.
type pending struct {
	ID, Value, Path string
}

// items builds a job's items from exactly one source. IDs become result folder names, so a value
// that is not a safe, unique file name gets its position instead.
func items(files []string, rng string, values []string) ([]pending, error) {
	return chunked(files, rng, values, 1)
}

// chunked is items, with a range cut into chunks of n (each item "first-last").
func chunked(files []string, rng string, values []string, n int) ([]pending, error) {
	if n < 1 {
		n = 1
	}
	used := 0
	for _, u := range []bool{len(files) > 0, rng != "", len(values) > 0} {
		if u {
			used++
		}
	}
	if used != 1 {
		return nil, errors.New("give the items with exactly one of --files, --range or --values")
	}
	var out []pending
	seen := map[string]bool{}
	add := func(id, value, path string) {
		if !api.SafeName(id) || seen[id] {
			id = strconv.Itoa(len(out) + 1)
			for seen[id] {
				id = "item-" + id
			}
		}
		seen[id] = true
		out = append(out, pending{id, value, path})
	}
	switch {
	case len(files) > 0:
		for _, f := range files {
			add(filepath.Base(f), filepath.Base(f), f)
		}
	case rng != "":
		a, b, ok := strings.Cut(rng, "-")
		lo, e1 := strconv.Atoi(a)
		hi, e2 := strconv.Atoi(b)
		if !ok || e1 != nil || e2 != nil || hi < lo {
			return nil, fmt.Errorf("--range %q: use FIRST-LAST, e.g. 1-250", rng)
		}
		if hi-lo+1 > hub.MaxItems {
			return nil, fmt.Errorf("--range %q: at most %d items", rng, hub.MaxItems)
		}
		for i := lo; i <= hi; i += n {
			v := strconv.Itoa(i)
			if n > 1 {
				v += "-" + strconv.Itoa(min(i+n-1, hi))
			}
			add(v, v, "")
		}
	default:
		for _, v := range values {
			add(v, v, "")
		}
	}
	return out, nil
}

func expandGlobs(pats []string) ([]string, error) {
	var out []string
	for _, p := range pats {
		m, err := filepath.Glob(p)
		if err != nil {
			return nil, fmt.Errorf("--files %q: %w", p, err)
		}
		if len(m) == 0 {
			if _, err := os.Stat(p); err != nil {
				return nil, fmt.Errorf("--files %q matches no file", p)
			}
			m = []string{p}
		}
		for _, f := range m {
			if st, err := os.Stat(f); err == nil && st.Mode().IsRegular() {
				out = append(out, f)
			}
		}
	}
	return naturalSort(out), nil
}

// naturalSort orders names as people do: page2 before page10.
func naturalSort(names []string) []string {
	key := func(s string) []string {
		var parts []string
		for i := 0; i < len(s); {
			j := i
			digit := s[i] >= '0' && s[i] <= '9'
			for j < len(s) && (s[j] >= '0' && s[j] <= '9') == digit {
				j++
			}
			p := s[i:j]
			if digit {
				p = fmt.Sprintf("%020s", strings.TrimLeft(p, "0"))
			}
			parts = append(parts, p)
			i = j
		}
		return parts
	}
	sort.SliceStable(names, func(a, b int) bool {
		ka, kb := key(names[a]), key(names[b])
		for i := 0; i < len(ka) && i < len(kb); i++ {
			if ka[i] != kb[i] {
				return ka[i] < kb[i]
			}
		}
		return len(ka) < len(kb)
	})
	return names
}

var presetUsage = map[string]string{
	"render": "usage: swarm render scene.blend --frames 1-250 [--chunk 10] [--gpu]\nRenders frames with Blender on every machine that has it; PNGs come back per chunk.\n\nFlags:\n",
	"video":  "usage: swarm video --files 'clips/*.mov' [--gpu] [--args '-c:v libx265 -crf 26']\nTranscodes each file with ffmpeg (H.264, or NVENC with --gpu) into <name>.mp4.\n\nFlags:\n",
	"sweep":  "usage: swarm sweep train.py --values 0.1,0.01,0.001 [--gpu]\nRuns `python3 train.py <value> <out folder>` once per value (or --range); whatever it writes to the out folder comes back.\n\nFlags:\n",
	"ocr":    "usage: swarm ocr --files 'scans/*.png' [--lang eng+hin]\nReads each page with Tesseract; results include all.txt with every page in order.\n\nFlags:\n",
}

func cmdRun(preset string, args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	fs.Usage = func() {
		if u := presetUsage[preset]; u != "" {
			fmt.Fprint(os.Stderr, u)
		} else {
			fmt.Fprint(os.Stderr, runUsage)
		}
		fs.PrintDefaults()
	}
	var input string
	if preset == "render" || preset == "sweep" {
		if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			input, args = args[0], args[1:]
		}
	}
	frames := fs.String("frames", "", "render: frames FIRST-LAST (same as --range)")
	chunk := fs.Int("chunk", 1, "render: frames per task")
	lang := fs.String("lang", "eng", "ocr: Tesseract languages, e.g. eng+hin")
	ffArgs := fs.String("args", "", "video: ffmpeg output arguments instead of the default codec settings")
	var files, with, values multi
	fs.Var(&files, "files", "input files, one item each (glob; repeatable)")
	fs.Var(&with, "with", "file every task gets, e.g. a .blend scene or a script (repeatable)")
	rng := fs.String("range", "", "numbered items FIRST-LAST, e.g. frames 1-250")
	vals := fs.String("values", "", "comma-separated items, e.g. 0.1,0.01,0.001")
	valFile := fs.String("values-file", "", "file with one item per line")
	gpu := fs.Bool("gpu", false, "each task needs a GPU")
	cpus := fs.Int("cpus", 1, "cores each task uses")
	mem := fs.Int("mem", 0, "memory each task needs, in MB (also its limit)")
	needs := fs.String("needs", "", "tools a machine must have, comma-separated (blender, ffmpeg, tesseract, python3)")
	netOK := fs.Bool("net", false, "allow tasks to use the network")
	verify := fs.Bool("verify", false, "run every task on two machines and compare results")
	shell := fs.Bool("shell", false, "run the command through the shell (sh, or cmd on Windows)")
	timeout := fs.Duration("timeout", 0, "longest a task may run, e.g. 30m (default 24h)")
	name := fs.String("name", "", "job name")
	merge := fs.String("merge", "", `"text" also joins every .txt result into all.txt`)
	outDir := fs.String("out", "", "where results go (default ./dcn-<job>)")
	detach := fs.Bool("detach", false, "submit and return; fetch results later with swarm status")
	fs.Parse(args)
	argv := fs.Args()
	if preset != "" {
		if input == "" && len(argv) > 0 {
			input = argv[0]
		}
		argv = nil
		if *frames != "" {
			*rng = *frames
		}
		if input != "" {
			if _, err := os.Stat(input); err != nil {
				return err
			}
			with = append(multi{input}, with...)
		}
	} else if len(argv) == 0 {
		fs.Usage()
		return errors.New("no command given after --")
	}
	if *vals != "" {
		values = strings.Split(*vals, ",")
	}
	if *valFile != "" {
		b, err := os.ReadFile(*valFile)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				values = append(values, l)
			}
		}
	}
	paths, err := expandGlobs(files)
	if err != nil {
		return err
	}
	its, err := chunked(paths, *rng, values, *chunk)
	if err != nil {
		return err
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	sp := api.JobSpec{Name: *name, Argv: argv, Shell: *shell, Verify: *verify, Merge: *merge,
		Needs: api.Needs{CPUs: *cpus, MemMB: *mem, GPU: *gpu, Net: *netOK}, TimeoutSec: int(timeout.Seconds())}
	if preset != "" {
		in := ""
		if input != "" {
			in = filepath.Base(input)
		}
		if err := presets.Apply(preset, presets.Options{Input: in, GPU: *gpu, Lang: *lang, Args: *ffArgs}, &sp); err != nil {
			return err
		}
	}
	if f := strings.Fields(sp.Argv[0]); sp.Name == "" && len(f) > 0 {
		sp.Name = filepath.Base(f[0])
	}
	for _, t := range strings.Split(*needs, ",") {
		if t = strings.TrimSpace(t); t != "" {
			sp.Needs.Tools = append(sp.Needs.Tools, t)
		}
	}
	for _, w := range with {
		f, err := c.Upload(ctx, w, filepath.Base(w))
		if err != nil {
			return fmt.Errorf("uploading %s: %w", w, err)
		}
		sp.Shared = append(sp.Shared, f)
	}
	for i, it := range its {
		item := api.Item{ID: it.ID, Value: it.Value}
		if it.Path != "" {
			fmt.Fprintf(os.Stderr, "\ruploading %d/%d", i+1, len(its))
			f, err := c.Upload(ctx, it.Path, filepath.Base(it.Path))
			if err != nil {
				return fmt.Errorf("uploading %s: %w", it.Path, err)
			}
			item.Files = []api.File{f}
		}
		sp.Items = append(sp.Items, item)
	}
	if nodes, err := c.Nodes(); err == nil {
		if m := missing(sp.Needs, nodes); m == "an online machine" {
			fmt.Fprintln(os.Stderr, "note: no machine is online yet; the job waits until one joins")
		} else if m != "" {
			fmt.Fprintf(os.Stderr, "note: no online machine has %s yet; the job waits until one joins\n", m)
		}
	}
	id, err := c.Submit(sp)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\rjob %s: %d tasks submitted\n", id, len(sp.Items))
	if *detach {
		return nil
	}
	start := time.Now()
	v, err := c.Wait(ctx, id, time.Second, func(v api.JobView) {
		fmt.Fprintf(os.Stderr, "\r%s  %s   ", progress(v), time.Since(start).Round(time.Second))
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintf(os.Stderr, "stopped watching; the job keeps running. `swarm cancel %s` stops it.\n", id)
			return nil
		}
		return err
	}
	return finish(c, v, *outDir)
}

// missing names what no online machine offers for these needs, or "" if some machine fits.
func missing(n api.Needs, nodes []api.NodeView) string {
	what := ""
	for _, nd := range nodes {
		if nd.State != "online" {
			continue
		}
		lack := ""
		for _, t := range n.Tools {
			if _, ok := nd.Info.Tools[t]; !ok {
				lack = t
				break
			}
		}
		if lack == "" && n.GPU && len(nd.Info.GPUs) == 0 {
			lack = "a GPU"
		}
		if lack == "" && max(1, n.CPUs) > hub.Offered(nd.Info) {
			lack = fmt.Sprintf("%d offered CPU cores", n.CPUs)
		}
		if lack == "" && n.MemMB > nd.Info.MemMB*8/10 {
			lack = fmt.Sprintf("%d MB of free memory", n.MemMB)
		}
		if lack == "" {
			return ""
		}
		what = lack
	}
	if what == "" && len(n.Tools) > 0 {
		what = n.Tools[0]
	}
	if what == "" && n.GPU {
		what = "a GPU"
	}
	if what == "" {
		what = "an online machine"
	}
	return what
}

func progress(v api.JobView) string {
	return fmt.Sprintf("%d/%d done, %d running, %d failed", v.Counts["done"], v.Total, v.Counts["running"]+v.Counts["verifying"], v.Counts["failed"])
}

type collector interface {
	Collect(api.JobView, string) error
}

func finish(c collector, v api.JobView, out string) error {
	if out == "" {
		out = "swarm-" + v.ID
	}
	if err := c.Collect(v, out); err != nil {
		return err
	}
	failed := 0
	for _, t := range v.Tasks {
		if t.State != "failed" {
			continue
		}
		failed++
		if failed <= 3 && len(t.Tries) > 0 {
			last := t.Tries[len(t.Tries)-1]
			fmt.Fprintf(os.Stderr, "item %s failed on %s (exit %d) %s\n%s\n", t.Item.ID, last.Node, last.ExitCode, last.Error, tailLines(last.Log, 8))
		}
	}
	fmt.Printf("job %s %s: %s; results in %s\n", v.ID, v.Status, progress(v), out)
	if failed > 0 {
		return fmt.Errorf("%d items failed", failed)
	}
	return nil
}

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return "  | " + strings.Join(lines, "\n  | ")
}

func cmdStatus(args []string) error {
	c, err := hubClient()
	if err != nil {
		return err
	}
	if len(args) == 1 {
		v, err := c.Job(args[0])
		if err != nil {
			return err
		}
		fmt.Printf("job %s %q %s by %s: %s\n", v.ID, v.Name, v.Status, v.By, progress(v))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ITEM\tSTATE\tMACHINE\tTRIES\tNOTE")
		for _, t := range v.Tasks {
			note := ""
			if n := len(t.Tries); n > 0 && t.State != "done" {
				note = t.Tries[n-1].Error
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", t.Item.ID, t.State, t.Node, len(t.Tries), note)
		}
		w.Flush()
		if v.Status != "running" {
			fmt.Printf("\nfetch results: swarm status %s --get [folder]\n", v.ID)
		}
		return nil
	}
	if len(args) >= 2 && args[1] == "--get" {
		v, err := c.Job(args[0])
		if err != nil {
			return err
		}
		out := ""
		if len(args) > 2 {
			out = args[2]
		}
		return finish(c, v, out)
	}
	nodes, err := c.Nodes()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "MACHINE\tSTATE\tOS\tCORES\tFREE RAM\tGPU\tRUNNING\tDONE")
	for _, n := range nodes {
		g := "-"
		if len(n.Info.GPUs) > 0 {
			g = n.Info.GPUs[0].Name
		}
		fmt.Fprintf(w, "%s\t%s\t%s/%s\t%d\t%.1f GB\t%s\t%d\t%d\n", n.Info.Name, n.State, n.Info.OS, n.Info.Arch, n.Info.Cores, float64(n.Info.FreeMemMB)/1024, g, n.Running, n.Done)
	}
	w.Flush()
	printSessions(c)
	jobs, err := c.Jobs()
	if err != nil {
		return err
	}
	if len(jobs) > 0 {
		fmt.Println()
		w = tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "JOB\tNAME\tSTATUS\tPROGRESS")
		for _, j := range jobs {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", j.ID, j.Name, j.Status, progress(j))
		}
		w.Flush()
	}
	return nil
}

func cmdCancel(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: swarm cancel <job>")
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	if err := c.Cancel(args[0]); err != nil {
		return err
	}
	fmt.Println("canceled", args[0])
	return nil
}
