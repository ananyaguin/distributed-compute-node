package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dcn/internal/api"
	"dcn/internal/hwinfo"
)

// AI images: every machine that ran `swarm setup-ai` paints some of the pictures for one prompt.

//go:embed imagine.py
var imagineScript string

const imagesPerTask = 4

func imagineDir() string { return filepath.Join(home(), "imagegen") }

func venvPython(dir string) string {
	if isWindows {
		return filepath.Join(dir, "venv", "Scripts", "python.exe")
	}
	return filepath.Join(dir, "venv", "bin", "python")
}

// imagegenTool is the "imagegen" tool once setup-ai finished on this machine.
func imagegenTool() (hwinfo.Tool, bool) {
	d := imagineDir()
	if _, err := os.Stat(filepath.Join(d, "ready")); err != nil {
		return hwinfo.Tool{}, false
	}
	return hwinfo.Tool{Name: "imagegen", Path: venvPython(d), Version: "SD-Turbo"}, true
}

// imagineSpec is a job that paints n pictures of prompt, imagesPerTask seeds per task.
func imagineSpec(prompt string, n int) api.JobSpec {
	sp := api.JobSpec{Name: "imagine", Argv: []string{"{swarm}", "compute", "imagine", prompt, "{item}", "{out}"},
		Needs: api.Needs{Tools: []string{"imagegen"}, CPUs: 4, MemMB: 6000}, TimeoutSec: 1800}
	for a := 0; a < n; a += imagesPerTask {
		b := min(n, a+imagesPerTask) - 1
		sp.Items = append(sp.Items, api.Item{ID: strconv.Itoa(a), Value: fmt.Sprintf("%d-%d", a, b)})
	}
	return sp
}

// computeImagine is the task: swarm compute imagine <prompt> <first-last> <out folder>.
// DCN_IMAGEGEN, set by the node, says where setup-ai put the model.
func computeImagine(args []string) error {
	dir := os.Getenv("DCN_IMAGEGEN")
	if len(args) != 3 || dir == "" {
		return errors.New("usage: swarm compute imagine <prompt> <first-last> <out folder> (on a machine that ran swarm setup-ai)")
	}
	if len(args[0]) > 400 {
		return errors.New("prompt too long")
	}
	a, b, ok := strings.Cut(args[1], "-")
	first, e1 := strconv.Atoi(a)
	last, e2 := strconv.Atoi(b)
	if !ok || e1 != nil || e2 != nil || first < 0 || last < first || last-first > 64 {
		return fmt.Errorf("bad seeds %q", args[1])
	}
	env := append(os.Environ(), "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "PYTHONNOUSERSITE=1")
	// replace this process (where the OS can), so the sandbox's /proc/self rule still holds for CUDA
	return execReplace(venvPython(dir), pythonArgv(dir, "-c", imagineScript, args[0], args[1], args[2], filepath.Join(dir, "model")), env)
}

// pythonArgv is the argv for the venv's python. argv[0] must be its full path: python finds its venv from it.
func pythonArgv(dir string, args ...string) []string {
	return append([]string{venvPython(dir)}, args...)
}

// cmdImagine sends an imagine job and saves the pictures.
func cmdImagine(args []string) error {
	fs := flag.NewFlagSet("imagine", flag.ExitOnError)
	n := fs.Int("n", 16, "how many pictures")
	out := fs.String("out", "swarm-images", "folder for the pictures")
	fs.Parse(args)
	prompt := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if prompt == "" || *n < 1 || *n > 512 {
		return errors.New(`usage: swarm imagine [-n 16] [-out folder] "a city made of glass at sunset"`)
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	id, err := c.Submit(imagineSpec(prompt, *n))
	if err != nil {
		return err
	}
	fmt.Printf("job %s: %d pictures of %q. Machines that ran swarm setup-ai paint them.\n", id, *n, prompt)
	ctx, stop := signalContext()
	defer stop()
	start := time.Now()
	v, err := c.Wait(ctx, id, time.Second, func(v api.JobView) {
		fmt.Fprintf(os.Stderr, "\r%s  %s   ", progress(v), time.Since(start).Round(time.Second))
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	return finish(c, v, *out)
}

// cmdSetupAI installs Python packages and the SD-Turbo model (a few GB) so this machine can take
// imagine tasks. Tasks cannot reach the network, so everything is fetched here, once.
func cmdSetupAI(args []string) error {
	dir := imagineDir()
	py, err := findPython()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	run := func(what string, name string, args ...string) error {
		fmt.Println(what)
		cmd := exec.CommandContext(context.Background(), name, args...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	vpy := venvPython(dir)
	if _, err := os.Stat(vpy); err != nil {
		if err := run("Making a Python environment in "+dir, py, "-m", "venv", filepath.Join(dir, "venv")); err != nil {
			return err
		}
	}
	torch := []string{"-m", "pip", "install", "--upgrade", "torch"}
	if !isWindows && !hasNvidia() && runtime.GOOS != "darwin" { // no NVIDIA GPU: the CPU build is a tenth of the size
		torch = append(torch, "--index-url", "https://download.pytorch.org/whl/cpu")
	} else if isWindows && hasNvidia() {
		torch = append(torch, "--index-url", "https://download.pytorch.org/whl/cu124")
	}
	if err := run("Installing PyTorch (large download)", vpy, torch...); err != nil {
		return err
	}
	if err := run("Installing diffusers", vpy, "-m", "pip", "install", "--upgrade", "diffusers", "transformers", "accelerate", "safetensors"); err != nil {
		return err
	}
	get := `import sys, torch
from diffusers import AutoPipelineForText2Image
AutoPipelineForText2Image.from_pretrained("stabilityai/sd-turbo", variant="fp16", torch_dtype=torch.float16).save_pretrained(sys.argv[1])`
	cache := filepath.Join(dir, "download") // not ~/.cache: the saved model is the only copy kept
	os.Setenv("HF_HOME", cache)
	defer os.RemoveAll(cache)
	if err := run("Downloading the SD-Turbo model (about 2.5 GB)", vpy, "-c", get, filepath.Join(dir, "model")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte("sd-turbo\n"), 0o644); err != nil {
		return err
	}
	fmt.Println("Done. Restart SWARM AI on this machine and it will take AI image tasks.")
	return nil
}

func findPython() (string, error) {
	for _, n := range []string{"python3", "python", "py"} {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("Python 3.9 or newer is needed: install it from python.org, then run swarm setup-ai again")
}

func hasNvidia() bool { _, err := exec.LookPath("nvidia-smi"); return err == nil }
