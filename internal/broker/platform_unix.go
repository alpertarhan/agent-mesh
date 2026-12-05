//go:build !windows

package broker

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"syscall"
)

// pidAlive reports whether a process with this pid exists (best effort).
func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// lockFile takes an exclusive non-blocking advisory lock on f.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

// ListenMesh listens on the Unix socket at path.
func ListenMesh(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}

// DialMesh connects to the Unix socket at path.
func DialMesh(path string) (net.Conn, error) {
	return net.Dial("unix", path)
}

func checkSocketDir(dir string, st os.FileInfo) error {
	if st.Mode()&0o077 != 0 {
		return fmt.Errorf("socket directory %s has mode %o: group or other could reach the mesh socket; make it private (chmod 700) or use another socket path", dir, st.Mode()&0o777)
	}
	return nil
}

func checkSocketPath(path string) error {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s exists and is not a socket; move it away or use another socket path", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func clearSocket(path string) { _ = os.Remove(path) }

func secureSocket(path string) error { return os.Chmod(path, 0o600) }
