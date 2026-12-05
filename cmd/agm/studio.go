package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

var lookPath = exec.LookPath // a test seam

func studioCommand(args []string) error {
	bin, err := findStudioBinary()
	if err != nil {
		return err
	}
	return runStudio(bin, args)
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

func runStudio(bin string, args []string) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 {
		return exitCode(exitErr.ExitCode())
	}
	return fmt.Errorf("agm-studio: %w", err)
}
