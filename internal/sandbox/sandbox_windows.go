package sandbox

import (
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	idlePriorityClass     = 0x00000040
)

func command(sp Spec) (*exec.Cmd, error) { return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil }

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | idlePriorityClass}
}

func afterStart(cmd *exec.Cmd, sp Spec) any { return nil }

func killTree(cmd *exec.Cmd, _ any) { cmd.Process.Kill() }

func watchMemory(pid, mb int, over chan struct{}) func() { return func() {} }
