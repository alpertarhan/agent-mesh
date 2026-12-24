//go:build !windows

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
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

// waitLock queues the waiters of one session: a second agm inbox --wait blocks here instead
// of replacing the first. One file serves every session; a shared offset only queues two
// sessions' waiters behind each other.
func waitLock(session string) (io.Closer, error) {
	f, err := os.OpenFile(filepath.Join(filepath.Dir(socketPath()), "wait.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(session))
	lk := syscall.Flock_t{Type: syscall.F_WRLCK, Start: int64(binary.BigEndian.Uint64(sum[:]) >> 24), Len: 1}
	for err = syscall.EINTR; err == syscall.EINTR; {
		err = syscall.FcntlFlock(f.Fd(), syscall.F_SETLKW, &lk)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

var processTable = unixProcessTable

func unixProcessTable() func(pid int) (string, int, bool) {
	if runtime.GOOS == "linux" {
		return func(pid int) (string, int, bool) {
			b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
			if err != nil {
				return "", 0, false
			}
			return parseStat(b)
		}
	}
	var (
		once  sync.Once
		procs map[int]unixProc
	)
	return func(pid int) (string, int, bool) {
		once.Do(func() {
			// Hooks inherit the harness's PATH, which may contain workspace tools.
			if b, err := exec.Command("/bin/ps", "-ww", "-eo", "pid=,ppid=,comm=").Output(); err == nil {
				procs = parsePS(b)
			}
		})
		p, ok := procs[pid]
		return p.name, p.parent, ok
	}
}
