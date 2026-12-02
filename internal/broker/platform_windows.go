//go:build windows

package broker

import (
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Windows has no Unix sockets on every supported build, and some Windows
// runtimes (notably Wine) have no AF_UNIX at all. Use a deterministic
// loopback TCP address derived from the socket path instead. The path is
// still used for lock and state files, so one mesh per directory stays
// enforced by lockFile.
func meshAddr(path string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(filepath.Clean(path))))
	return fmt.Sprintf("127.0.0.1:%d", 30000+h.Sum32()%30000)
}

// ListenMesh listens on the loopback port mapped from path.
func ListenMesh(path string) (net.Listener, error) {
	return net.Listen("tcp", meshAddr(path))
}

// DialMesh connects to the loopback port mapped from path.
func DialMesh(path string) (net.Conn, error) {
	return net.Dial("tcp", meshAddr(path))
}

// Windows reports POSIX-looking modes for directories; private-directory
// checks are meaningless there, so only the real filesystem errors matter.
func checkSocketDir(_ string, _ os.FileInfo) error { return nil }

func checkSocketPath(_ string) error { return nil }

func clearSocket(_ string) {}

func secureSocket(_ string) error { return nil }

// pidAlive on Windows: os.FindProcess is the portable pid lookup. A stale pid
// can only delay garbage collection, never delete a live session.
func pidAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	return err == nil && p != nil
}

// lockFile takes an exclusive non-blocking lock on f via LockFileEx.
func lockFile(f *os.File) error {
	return windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &windows.Overlapped{},
	)
}
