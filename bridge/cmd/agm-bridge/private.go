//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func owned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

func privateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || !owned(info) || info.Mode().Perm() != 0700 {
		return fmt.Errorf("%s must be a private directory owned by you (0700)", dir)
	}
	return nil
}

func privateFile(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		closeResource(f)
		return nil, err
	}
	if !info.Mode().IsRegular() || !owned(info) || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		closeResource(f)
		return nil, fmt.Errorf("%s must be a private regular file owned by you (0600)", path)
	}
	return f, nil
}

func trustedDir(dir string, create bool) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := trustedComponents(dir, create); err != nil {
		return err
	}
	return privateDir(dir)
}

// Check each component before descending, even when another process won
// the race to create a missing directory beneath a sticky parent.
func trustedComponents(dir string, create bool) error {
	p := "/"
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		p = filepath.Join(p, part)
		info, err := os.Lstat(p)
		if create && errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err = os.Lstat(p)
		}
		if err != nil {
			return err
		}
		root := info.Sys().(*syscall.Stat_t).Uid == 0
		// macOS spells these aliases both relative to / and absolute.
		if runtime.GOOS == "darwin" && root && (p == "/tmp" || p == "/var") && info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if target != "private"+p && target != "/private"+p {
				return fmt.Errorf("unexpected system alias %s", p)
			}
			if err := trustedComponents("/private"+p, false); err != nil {
				return err
			}
			continue
		}
		writable := info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0
		if !info.IsDir() || !root && !owned(info) || writable {
			return fmt.Errorf("unsafe directory component %s", p)
		}
	}
	return nil
}

func lockDir(dir string) (*os.File, error) {
	if err := trustedDir(dir, true); err != nil {
		return nil, err
	}
	f, err := privateFile(filepath.Join(dir, "state.lock"), os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		closeResource(f)
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return f, nil
}

func checkSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Type() != os.ModeSocket || !owned(info) {
		return errors.New("expected a Unix socket owned by you")
	}
	return nil
}
