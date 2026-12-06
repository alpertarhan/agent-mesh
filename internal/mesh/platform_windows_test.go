package mesh

import (
	"errors"
	"syscall"
)

const (
	testAcceptLimit    = syscall.Errno(10024)
	testKilledExitCode = 1
)

func limitTestLog(uint64) error { return errors.New("RLIMIT_FSIZE is Unix-only") }
