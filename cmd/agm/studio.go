package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

var lookPath = exec.LookPath // a test seam

func studioCommand(args []string) error {
	bin, err := findStudioBinary()
	if err != nil {
		return err
	}
	// Replace this process: a signal sent to the agm process must also stop Studio.
	return syscall.Exec(bin, append([]string{bin}, args...), os.Environ())
}

func findStudioBinary() (string, error) {
	if executable != nil {
		if exe, err := executable(); err == nil && exe != "" {
			candidate := filepath.Join(filepath.Dir(exe), "agm-studio")
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			}
		}
	}
	if bin, err := lookPath("agm-studio"); err == nil {
		return bin, nil
	}
	return "", fmt.Errorf("agm-studio not found: Studio ships with the release archive (install.sh or GitHub Releases) or next to agm")
}
