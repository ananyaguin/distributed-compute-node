//go:build !linux && !darwin && !windows

package sandbox

import "os/exec"

func command(sp Spec) (*exec.Cmd, error) { return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil }

func watchMemory(pid, mb int, over chan struct{}) func() { return func() {} }
func Level() string                                      { return "none: tasks run as this user without confinement" }
