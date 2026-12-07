//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

var detachAttr = &syscall.SysProcAttr{Setsid: true}

// daemonAbsent reports a dial error that means no daemon listens: no socket file, or one a
// dead daemon left behind.
func daemonAbsent(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)
}

// connDropped reports an error from a connection the daemon closed.
func connDropped(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

var processTable = func() func(pid int) (string, int, bool) { return parentOf }

func parentOf(pid int) (string, int, bool) {
	s := strconv.Itoa(pid)
	if b, err := os.ReadFile("/proc/" + s + "/stat"); err == nil {
		return parseStat(b)
	}
	b, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", s).Output()
	f := strings.Fields(string(b))
	if err != nil || len(f) < 2 {
		return "", 0, false
	}
	n, err := strconv.Atoi(f[0])
	return filepath.Base(strings.Join(f[1:], " ")), n, err == nil
}
