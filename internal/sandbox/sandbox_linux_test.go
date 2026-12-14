package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, sp Spec) (int, string, error) {
	t.Helper()
	var out bytes.Buffer
	sp.Stdout = &out
	if sp.Dir == "" {
		sp.Dir = t.TempDir()
	}
	code, err := Run(context.Background(), sp)
	return code, out.String(), err
}

func needLandlock(t *testing.T, abi int) {
	if v := landlockABI(); v < abi {
		t.Skipf("Landlock ABI %d < %d", v, abi)
	}
}

func TestTaskCannotReadOutsideItsFolder(t *testing.T) {
	needLandlock(t, 1)
	secret := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(secret, []byte("private"), 0o644)
	code, out, _ := run(t, Spec{Argv: []string{"cat", secret}})
	if code == 0 || strings.Contains(out, "private") {
		t.Fatalf("read a file outside its folder: exit %d %q", code, out)
	}
}

func TestTaskWritesOnlyInsideItsFolder(t *testing.T) {
	needLandlock(t, 1)
	dir, other := t.TempDir(), t.TempDir()
	code, out, err := run(t, Spec{Dir: dir, Argv: []string{"sh", "-c", "echo ok > inside.txt; echo bad > " + filepath.Join(other, "outside.txt")}})
	if _, e := os.Stat(filepath.Join(other, "outside.txt")); e == nil {
		t.Fatal("wrote outside its folder")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "inside.txt")); string(b) != "ok\n" {
		t.Fatalf("could not write inside: exit %d %v %q", code, err, out)
	}
}

func TestNetworkOnlyWhenAllowed(t *testing.T) {
	needLandlock(t, 4)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	argv := []string{"bash", "-c", fmt.Sprintf("echo hi > /dev/tcp/127.0.0.1/%d", port)}
	if code, out, _ := run(t, Spec{Argv: argv}); code == 0 {
		t.Fatalf("connected without Net: %q", out)
	}
	if code, out, err := run(t, Spec{Argv: argv, Net: true}); code != 0 {
		t.Fatalf("could not connect with Net: exit %d %v %q", code, err, out)
	}
}

func TestMemoryCapStopsAHog(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	start := time.Now()
	_, _, err := run(t, Spec{Argv: []string{"python3", "-c", "import time; x = b'x' * (400 << 20); time.sleep(20)"}, MemMB: 100})
	if err == nil || !strings.Contains(err.Error(), "memory limit") || time.Since(start) > 10*time.Second {
		t.Fatalf("hog not stopped: %v after %s", err, time.Since(start))
	}
}

func TestTimeoutKillsTheWholeTask(t *testing.T) {
	_, _, err := run(t, Spec{Argv: []string{"sh", "-c", "sleep 37.25 & sleep 37.25"}, Timeout: 500 * time.Millisecond})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("got %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if out, _ := exec.Command("pgrep", "-f", "sleep 37.25").Output(); len(out) > 0 {
		exec.Command("pkill", "-f", "sleep 37.25").Run()
		t.Fatalf("left processes behind: %s", out)
	}
}

func TestToolsAndSystemLibrariesStillWork(t *testing.T) {
	needLandlock(t, 1)
	code, out, err := run(t, Spec{Argv: []string{"python3", "-c", "import json, ssl; print(json.dumps([1]))"}})
	if code != 0 || !strings.Contains(out, "[1]") {
		t.Fatalf("exit %d %v %q", code, err, out)
	}
}

// CUDA (and so NVENC, PyTorch, Blender's GPU render) writes to the process's own /proc entries.
func TestTaskCanWriteItsOwnProcEntries(t *testing.T) {
	needLandlock(t, 1)
	code, out, err := run(t, Spec{Argv: []string{"sh", "-c", "echo dcn-task > /proc/$$/comm && cat /proc/$$/comm"}})
	if code != 0 || !strings.Contains(out, "dcn-task") {
		t.Fatalf("exit %d %v %q", code, err, out)
	}
}

func TestGPUEncoderWorksInside(t *testing.T) {
	needLandlock(t, 1)
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		t.Skip("no NVIDIA GPU")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	code, out, err := run(t, Spec{Dir: dir, Argv: []string{"ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=10", "-t", "1", "-c:v", "h264_nvenc", filepath.Join(dir, "o.mp4")}})
	if code != 0 {
		t.Fatalf("exit %d %v %q", code, err, out)
	}
}

func TestNoUDPOrLocalSocketsWithoutNet(t *testing.T) {
	needLandlock(t, 1)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	sock := filepath.Join(t.TempDir(), "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	for name, code := range map[string]string{
		"udp":  `import socket; socket.socket(socket.AF_INET, socket.SOCK_DGRAM).sendto(b"x", ("127.0.0.1", 9))`,
		"unix": `import socket,sys; socket.socket(socket.AF_UNIX).connect(sys.argv[1])`,
	} {
		argv := []string{"python3", "-c", code, sock}
		if rc, out, _ := run(t, Spec{Argv: argv}); rc == 0 {
			t.Errorf("%s worked without Net: %q", name, out)
		}
		if rc, out, err := run(t, Spec{Argv: argv, Net: true, AllowRead: []string{filepath.Dir(sock)}}); rc != 0 {
			t.Errorf("%s failed with Net: exit %d %v %q", name, rc, err, out)
		}
	}
}
