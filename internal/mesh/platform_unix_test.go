//go:build !windows

package mesh

import (
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const (
	testAcceptLimit    = syscall.EMFILE
	testKilledExitCode = -1
)

func limitTestLog(limit uint64) error {
	signal.Ignore(syscall.SIGXFSZ)
	return syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit})
}

func TestCheckSocketPath(t *testing.T) {
	exact := "/" + strings.Repeat("a", maxSocketPath-1)
	if err := checkSocketPath(exact); err != nil {
		t.Fatalf("exact maxSocketPath (%d) rejected: %v", len(exact), err)
	}
	tooLong := exact + "b"
	err := checkSocketPath(tooLong)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("path of %d bytes accepted: %v", len(tooLong), err)
	}
	dir := filepath.Join(t.TempDir(), "never-created")
	if d, err := Start(tooLong, dir); err == nil {
		_ = d.Close()
		t.Fatal("Start accepted overlong socket path")
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Start created state dir %s despite overlong socket path: %v", dir, err)
	}
}
