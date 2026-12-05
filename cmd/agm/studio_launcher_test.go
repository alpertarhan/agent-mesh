package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, name, script string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindStudioBinaryPrefersExecutableDirectory(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, "agm-studio")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldExecutable, oldLookPath := executable, lookPath
	t.Cleanup(func() { executable, lookPath = oldExecutable, oldLookPath })
	executable = func() (string, error) { return filepath.Join(dir, "agm"), nil }
	lookPath = func(name string) (string, error) { return filepath.Join(t.TempDir(), "agm-studio"), nil }
	got, err := findStudioBinary()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestFindStudioBinaryUsesPath(t *testing.T) {
	want := writeExecutable(t, "agm-studio", "#!/bin/sh\n")
	oldExecutable, oldLookPath := executable, lookPath
	t.Cleanup(func() { executable, lookPath = oldExecutable, oldLookPath })
	executable = func() (string, error) { return filepath.Join(t.TempDir(), "agm"), nil }
	lookPath = func(name string) (string, error) { return want, nil }
	got, err := findStudioBinary()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestFindStudioBinaryMissing(t *testing.T) {
	oldExecutable, oldLookPath := executable, lookPath
	t.Cleanup(func() { executable, lookPath = oldExecutable, oldLookPath })
	executable = func() (string, error) { return filepath.Join(t.TempDir(), "agm"), nil }
	lookPath = func(name string) (string, error) { return "", exec.ErrNotFound }
	_, err := findStudioBinary()
	if err == nil || !strings.Contains(err.Error(), "agm-studio not found") || !strings.Contains(err.Error(), "release archive") {
		t.Fatalf("missing error = %v", err)
	}
	if strings.Count(err.Error(), "\n") != 0 {
		t.Fatalf("missing error is not one line: %q", err.Error())
	}
}

func TestRunStudioPassesArgumentsAndExitCode(t *testing.T) {
	stub := writeExecutable(t, "agm-studio", "#!/bin/sh\nprintf '%s\n' \"$@\"\nexit 7\n")
	err := runStudio(stub, []string{"one", "two"})
	code, ok := err.(exitCode)
	if !ok || int(code) != 7 {
		t.Fatalf("runStudio error = %#v, want exitCode(7)", err)
	}
}
