package main

import (
	"os"
	"os/exec"
)

// execReplace runs the program and exits with its code (Windows cannot replace a process).
func execReplace(path string, argv, env []string) error {
	cmd := exec.Command(path, argv[1:]...)
	cmd.Env, cmd.Stdout, cmd.Stderr = env, os.Stdout, os.Stderr
	err := cmd.Run()
	if x, ok := err.(*exec.ExitError); ok {
		os.Exit(x.ExitCode())
	}
	return err
}
