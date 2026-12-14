//go:build !windows

package sandbox

import (
	"os/exec"
	"syscall"
)

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func afterStart(cmd *exec.Cmd, sp Spec) any {
	syscall.Setpriority(syscall.PRIO_PGRP, cmd.Process.Pid, 19) // lowest priority: the machine's own user comes first
	return nil
}

func killTree(cmd *exec.Cmd, _ any) {
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
