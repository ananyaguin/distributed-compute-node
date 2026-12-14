// Package hwinfo describes this machine: cores, memory, GPUs, battery and the tools jobs can use.
package hwinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"dcn/internal/api"
)

type Tool struct {
	Name, Path, Version string
}

// toolSpecs: name, version flag, extra places to look besides PATH (globs).
var toolSpecs = []struct {
	name, flag string
	cmds       []string
	extra      map[string][]string
}{
	{"blender", "--version", []string{"blender"}, map[string][]string{
		"darwin":  {"/Applications/Blender.app/Contents/MacOS/Blender"},
		"windows": {`C:\Program Files\Blender Foundation\Blender*\blender.exe`}}},
	{"ffmpeg", "-version", []string{"ffmpeg"}, map[string][]string{"darwin": {"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"}}},
	{"tesseract", "--version", []string{"tesseract"}, map[string][]string{
		"darwin": {"/opt/homebrew/bin/tesseract", "/usr/local/bin/tesseract"}, "windows": {`C:\Program Files\Tesseract-OCR\tesseract.exe`}}},
	{"python3", "--version", []string{"python3", "python"}, nil},
	{"nvidia-smi", "--version", []string{"nvidia-smi"}, map[string][]string{"windows": {`C:\Windows\System32\nvidia-smi.exe`}}},
}

func run(timeout time.Duration, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return strings.TrimSpace(s)
}

// Tools finds the known tools on this machine. Windows Store "python" stubs (which only open the
// Store) are skipped because their version check fails.
func Tools() []Tool {
	var out []Tool
	for _, sp := range toolSpecs {
		var cands []string
		for _, c := range sp.cmds {
			if p, err := exec.LookPath(c); err == nil {
				cands = append(cands, p)
			}
		}
		for _, g := range sp.extra[runtime.GOOS] {
			m, _ := filepath.Glob(g)
			cands = append(cands, m...)
		}
		for _, p := range cands {
			v := firstLine(run(5*time.Second, p, sp.flag))
			if v != "" && !strings.Contains(strings.ToLower(v), "not found") {
				out = append(out, Tool{Name: sp.name, Path: p, Version: v})
				break
			}
		}
	}
	return out
}

// Static is what does not change while dcn runs.
func Static(name string, cpuShare int, tools []Tool) api.NodeInfo {
	if name == "" {
		name, _ = os.Hostname()
	}
	in := api.NodeInfo{Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, Cores: runtime.NumCPU(), CPUShare: cpuShare, Tools: map[string]string{}}
	in.MemMB, in.FreeMemMB = memory()
	in.GPUs = gpus()
	for _, t := range tools {
		in.Tools[t.Name] = t.Version
	}
	if len(in.GPUs) > 0 {
		in.Tools["gpu"] = in.GPUs[0].Name
	}
	return in
}

// Refresh updates what changes: free memory and battery.
func Refresh(in *api.NodeInfo) {
	_, in.FreeMemMB = memory()
	in.OnBattery = onBattery()
	in.CPUPct = cpuNow()
}

var cpuMu sync.Mutex
var lastIdle, lastTotal uint64

// sinceLast turns cumulative idle and total CPU times into the percent busy since the last call.
func sinceLast(idle, total uint64) int {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	di, dt := idle-lastIdle, total-lastTotal
	first := lastTotal == 0
	lastIdle, lastTotal = idle, total
	if first || dt == 0 || di > dt {
		return 0
	}
	return int(100 * (dt - di) / dt)
}

func nvidia() []api.GPU {
	out := run(10*time.Second, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	var gs []api.GPU
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, mem, ok := strings.Cut(line, ",")
		if !ok || strings.Contains(line, "NVIDIA-SMI has failed") {
			continue
		}
		vram, _ := strconv.Atoi(strings.TrimSpace(mem))
		gs = append(gs, api.GPU{Name: strings.TrimSpace(name), VRAMMB: vram, Vendor: "nvidia"})
	}
	return gs
}
