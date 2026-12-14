package sandbox

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// command starts this program again as the launcher (see landlock_linux.go), which confines
// itself and then becomes the task.
func command(sp Spec) (*exec.Cmd, error) {
	if landlockABI() == 0 {
		return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil
	}
	exe := lookPath(sp.Argv[0])
	if !filepath.IsAbs(exe) {
		return nil, fmt.Errorf("program %q not found", sp.Argv[0])
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	r := rules{Exe: exe, Net: sp.Net, Write: []string{sp.Dir},
		Read: append([]string{filepath.Dir(exe)}, sp.AllowRead...)}
	b, _ := json.Marshal(r)
	cmd := exec.Command(self, sp.Argv...)
	cmd.Args[0] = sp.Argv[0]
	cmd.Env = []string{envKey + "=" + string(b)} // env() adds the rest in Run
	return cmd, nil
}

// watchMemory sums the resident memory of the task's process group every second.
func watchMemory(pid, mb int, over chan struct{}) func() {
	if mb <= 0 {
		return func() {}
	}
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if groupRSSKB(pid) > mb*1024 {
					close(over)
					return
				}
			}
		}
	}()
	return func() { close(stop) }
}

func groupRSSKB(pgid int) int {
	total := 0
	dirs, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, f := range dirs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		fs := strings.Fields(s[i+1:]) // fields from 3 (state) on: pgrp is field 5, rss (pages) field 24
		if len(fs) < 22 {
			continue
		}
		if g, _ := strconv.Atoi(fs[2]); g != pgid {
			continue
		}
		rss, _ := strconv.Atoi(fs[21])
		total += rss * os.Getpagesize() / 1024
	}
	return total
}
