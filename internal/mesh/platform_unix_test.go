//go:build !windows

package mesh

import (
	"os/signal"
	"syscall"
)

const (
	testAcceptLimit    = syscall.EMFILE
	testKilledExitCode = -1
)

func limitTestLog(limit uint64) error {
	signal.Ignore(syscall.SIGXFSZ)
	return syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: limit})
}
