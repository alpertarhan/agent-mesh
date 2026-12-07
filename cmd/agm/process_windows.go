package main

import (
	"errors"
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
	return func(pid int) (string, int, bool) {
		p, ok := procs[pid]
		return p.name, p.parent, ok
	}
}
