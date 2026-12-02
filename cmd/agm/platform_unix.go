//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
)

// processAlive reports whether pid still exists (best effort).
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// detach starts cmd in a new session so it survives the parent's exit.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
