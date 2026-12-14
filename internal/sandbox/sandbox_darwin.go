package sandbox

import (
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func command(sp Spec) (*exec.Cmd, error) { return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil }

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
