package apps

import (
	"os/exec"
	"syscall"
)

func signalGroup(cmd *exec.Cmd, _ syscall.Signal) { cmd.Process.Kill() }

func newGroup(cmd *exec.Cmd) {}
