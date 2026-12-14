package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// profile confines a task with the macOS sandbox: no writes outside its folder, no reading the
// users' and external disks' files, and no network unless allowed. Later rules win.
func profile(sp Spec) string {
	q := func(p string) string { return strconv.Quote(p) }
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n")
	b.WriteString("(deny file-write* (subpath \"/\"))\n")
	fmt.Fprintf(&b, "(allow file-write* (subpath %s) (subpath \"/dev\") (subpath \"/private/var/folders\"))\n", q(sp.Dir))
	b.WriteString("(deny file-read* (subpath \"/Users\") (subpath \"/Volumes\"))\n")
	read := append([]string{sp.Dir, filepath.Dir(lookPath(sp.Argv[0]))}, sp.AllowRead...)
	for _, p := range read {
		fmt.Fprintf(&b, "(allow file-read* (subpath %s))\n", q(p))
	}
	if !sp.Net {
		b.WriteString("(deny network-outbound (remote ip))\n(deny network-bind (local ip))\n")
	}
	return b.String()
}

// sandboxWorks checks once that this macOS still accepts our profiles.
var sandboxWorks = sync.OnceValue(func() bool {
	dir, err := os.MkdirTemp("", "dcn-probe")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	return exec.Command("/usr/bin/sandbox-exec", "-p", profile(Spec{Argv: []string{"/usr/bin/true"}, Dir: dir}), "/usr/bin/true").Run() == nil
})

func Level() string {
	if sandboxWorks() {
		return "macOS sandbox (files and network)"
	}
	return "none (macOS sandbox unavailable): tasks can read your files"
}

func command(sp Spec) (*exec.Cmd, error) {
	if !sandboxWorks() {
		return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil
	}
	return exec.Command("/usr/bin/sandbox-exec", append([]string{"-p", profile(sp)}, sp.Argv...)...), nil
}

// watchMemory sums the resident memory of the task's process group every 2 seconds using ps.
func watchMemory(pid, mb int, over chan struct{}) func() {
	if mb <= 0 {
		return func() {}
	}
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				out, _ := exec.Command("ps", "-A", "-o", "pgid=,rss=").Output()
				kb := 0
				for _, line := range strings.Split(string(out), "\n") {
					f := strings.Fields(line)
					if len(f) == 2 && f[0] == strconv.Itoa(pid) {
						n, _ := strconv.Atoi(f[1])
						kb += n
					}
				}
				if kb > mb*1024 {
					close(over)
					return
				}
			}
		}
	}()
	return func() { close(stop) }
}
