//go:build !windows

package main

import "syscall"

// execReplace becomes the program, keeping this process.
func execReplace(path string, argv, env []string) error { return syscall.Exec(path, argv, env) }
