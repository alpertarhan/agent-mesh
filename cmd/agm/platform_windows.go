//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// processAlive reports whether pid still exists. On Windows os.FindProcess is
// the portable lookup; it cannot detect an already-exited process until Wait,
// but a stale pid here only delays a wake-up, never loses a message.
func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}

// detach starts cmd in a new process group detached from the parent's console.
func detach(cmd *exec.Cmd) {
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP,
	}
}
