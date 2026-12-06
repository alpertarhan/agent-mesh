//go:build !windows

package main

import (
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// testBin stands for the installed binary in rendered files.
const testBin = "/opt/agm"

// tempRoot keeps socket paths short: macOS allows about 104 bytes.
const tempRoot = "/tmp"

// processGroup is the group a detached daemon leads: setsid makes it a group leader.
func processGroup() int {
	g, _ := syscall.Getpgid(0)
	return g
}

func TestDaemonStopsOnSignal(t *testing.T) {
	caught := make(chan os.Signal, 64) // a signal sent before the daemon listens must not kill the test
	signal.Notify(caught, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(caught)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Setenv("AGM_SOCKET", filepath.Join(socketDir(t), "agm.sock"))
		done := make(chan error, 1)
		go func() { done <- runCLI("", []string{"daemon"}, io.Discard) }()
		for stop := time.After(5 * time.Second); ; {
			requireOK(t, syscall.Kill(os.Getpid(), sig))
			select {
			case err := <-done:
				requireOK(t, err)
			case <-stop:
				t.Fatalf("the daemon kept running after %v", sig)
			case <-time.After(20 * time.Millisecond):
				continue
			}
			break
		}
	}
}
