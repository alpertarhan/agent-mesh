//go:build !windows

package mesh

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// EnsurePrivateDir creates path if missing and verifies its ownership and permissions.
func EnsurePrivateDir(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return CheckPrivateDir(path)
}

// CheckPrivateDir refuses anything but a directory of this user that no one else can reach.
func CheckPrivateDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !fi.IsDir() || !ok || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("mesh: %s must be a directory of this user that no one else can reach", path)
	}
	return nil
}

func lockState(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

var maxSocketPath = len(syscall.RawSockaddrUnix{}.Path) - 1

func checkSocketPath(path string) error {
	if len(path) > maxSocketPath {
		return fmt.Errorf("mesh: socket path exceeds %d bytes: %s", maxSocketPath, path)
	}
	return nil
}

func staleDialError(error) error { return nil }

func listenSocket(path string) (net.Listener, error) {
	if err := checkSocketPath(path); err != nil {
		return nil, err
	}
	_ = os.Remove(path) // left by a daemon that was killed
	ln, err := net.Listen("unix", path)
	if err == nil {
		err = os.Chmod(path, 0o600)
	}
	return ln, err
}

func acceptResourceError(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}

func socketReader(c net.Conn) io.Reader { return c }

const logOpenFlags = os.O_APPEND

func appendLog(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

func replaceSynced(tmp, path string) error {
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}

// Unix has no key store this program can rely on without a dependency; the 0700 directory protects the files.
func seal(data []byte) ([]byte, error)   { return data, nil }
func unseal(data []byte) ([]byte, error) { return data, nil }
func unsealed([]byte) bool               { return false }

// alive reports whether pid runs; EPERM means it runs as another user.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
