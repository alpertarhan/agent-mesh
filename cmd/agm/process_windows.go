package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const (
	detachedProcess = 0x8                  // DETACHED_PROCESS: no console of the caller's
	wsaENETDOWN     = syscall.Errno(10050) // what connect returns for a socket path that does not exist
	wsaECONNREFUSED = syscall.Errno(10061)
)

func waitLock(string) (io.Closer, error) {
	return nil, errors.New("agm inbox --wait is not on Windows")
}

var detachAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP, NoInheritHandles: true}

// daemonAbsent reports a dial error that means no daemon listens: no socket file, or one a
// dead daemon left behind.
func daemonAbsent(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, wsaENETDOWN) || errors.Is(err, wsaECONNREFUSED)
}

// connDropped reports an error from a connection the daemon closed.
func connDropped(err error) bool {
	return errors.Is(err, syscall.WSAECONNRESET) || errors.Is(err, syscall.WSAECONNABORTED) || errors.Is(err, syscall.ERROR_BROKEN_PIPE)
}

// processTable reads every process's parent and executable name in one snapshot.
var processTable = func() func(pid int) (string, int, bool) {
	type proc struct {
		name   string
		parent int
	}
	procs := map[int]proc{}
	if snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0); err == nil {
		defer syscall.CloseHandle(snap)
		e := syscall.ProcessEntry32{}
		e.Size = uint32(unsafe.Sizeof(e))
		for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
			name := strings.ToLower(syscall.UTF16ToString(e.ExeFile[:]))
			procs[int(e.ProcessID)] = proc{strings.TrimSuffix(name, ".exe"), int(e.ParentProcessID)}
		}
	}
	created := func(pid int) (t syscall.Filetime, ok bool) {
		h, err := syscall.OpenProcess(0x1000, false, uint32(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
		if err != nil {
			return t, false
		}
		defer syscall.CloseHandle(h)
		var x syscall.Filetime
		ok = syscall.GetProcessTimes(h, &t, &x, &x, &x) == nil // before t is read
		return t, ok
	}
	return func(pid int) (string, int, bool) {
		p, ok := procs[pid]
		// Windows keeps an exited parent's pid, which a newer process may have taken.
		if c, known := created(pid); known {
			if pc, known := created(p.parent); known && pc.Nanoseconds() > c.Nanoseconds() {
				p.parent = 0
			}
		}
		return p.name, p.parent, ok
	}
}
