// Package sandbox runs one task: lowest priority, its own folder, a filtered environment, a memory
// cap and a time limit, and on each OS whatever confinement that OS offers (see the _os files).
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Spec struct {
	Argv      []string
	Dir       string // the task folder: the only place the task may write
	Env       []string
	Net       bool // allow network access
	MemMB     int  // kill the task if its processes use more
	Timeout   time.Duration
	AllowRead []string // extra folders the task may read (the tool's install folder is added)
	Stdout    io.Writer
}

// envKeep are the variables a task inherits; everything else (tokens, keys) stays with the node.
var envKeep = []string{"PATH", "LANG", "LANGUAGE", "TZ", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "NUMBER_OF_PROCESSORS",
	"PROCESSOR_ARCHITECTURE", "PROCESSOR_IDENTIFIER", "LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH", "SYSTEMDRIVE", "PROGRAMFILES", "PROGRAMDATA"}

func env(sp Spec) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		ku := strings.ToUpper(k)
		keep := strings.HasPrefix(ku, "LC_") || strings.HasPrefix(ku, "CUDA_") || strings.HasPrefix(ku, "NVIDIA_")
		for _, e := range envKeep {
			keep = keep || ku == e
		}
		if keep {
			out = append(out, kv)
		}
	}
	tmp := filepath.Join(sp.Dir, "tmp")
	os.MkdirAll(tmp, 0o700)
	out = append(out, "HOME="+sp.Dir, "USERPROFILE="+sp.Dir, "TMPDIR="+tmp, "TEMP="+tmp, "TMP="+tmp, "DCN_TASK_DIR="+sp.Dir)
	return append(out, sp.Env...)
}

var ErrTimeout = errors.New("timed out")

// Run runs the task and returns its exit code. err is set when the task could not start, was
// stopped, timed out or went over its memory cap.
func Run(ctx context.Context, sp Spec) (int, error) {
	if len(sp.Argv) == 0 {
		return -1, errors.New("empty command")
	}
	if sp.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, sp.Timeout)
		defer cancel()
	}
	cmd, err := command(sp)
	if err != nil {
		return -1, err
	}
	cmd.Dir, cmd.Env = sp.Dir, append(cmd.Env, env(sp)...)
	if sp.Stdout != nil {
		cmd.Stdout, cmd.Stderr = sp.Stdout, sp.Stdout
	}
	prepare(cmd)
	if err := cmd.Start(); err != nil {
		return -1, fmt.Errorf("could not start %s: %w", sp.Argv[0], err)
	}
	job := afterStart(cmd, sp)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	overMem := make(chan struct{})
	stopWatch := watchMemory(cmd.Process.Pid, sp.MemMB, overMem)
	defer stopWatch()
	var why error
	select {
	case <-done:
	case <-overMem:
		why = fmt.Errorf("used more than its %d MB memory limit", sp.MemMB)
	case <-ctx.Done():
		why = errors.New("stopped")
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			why = fmt.Errorf("%w after %s", ErrTimeout, sp.Timeout)
		}
	}
	if why != nil {
		killTree(cmd, job)
		<-done
		return -1, why
	}
	killTree(cmd, job) // children left behind by a task that exited
	return cmd.ProcessState.ExitCode(), nil
}

// lookPath resolves the program, so the sandbox can let the task read its install folder.
func lookPath(argv0 string) string {
	if p, err := exec.LookPath(argv0); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			if r, err := filepath.EvalSymlinks(abs); err == nil {
				return r
			}
			return abs
		}
	}
	return argv0
}
