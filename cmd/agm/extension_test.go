package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestOpencodeListEntry(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	cfg := filepath.Join(dir, "cli.json")
	writeFixture(t, cfg, `{"plugins":["./herdr-opencode"],"theme":"x"}`, 0o640)
	for range 2 {
		requireOK(t, new(installer).opencodeInstall(home, testBin, true))
	}
	if got := readFixture(t, cfg); strings.Count(got, "./agent-mesh") != 1 || !strings.Contains(got, "./herdr-opencode") || !strings.Contains(got, `"theme": "x"`) {
		t.Fatalf("cli.json after install: %s", got)
	}
	if !strings.Contains(readFixture(t, filepath.Join(dir, "agent-mesh", "tui.js")), strconv.Quote(testBin)) {
		t.Fatal("plugin not rendered with the binary path")
	}
	requireOK(t, new(installer).opencodeInstall(home, "", false))
	if got := readFixture(t, cfg); strings.Contains(got, "agent-mesh") || !strings.Contains(got, "./herdr-opencode") {
		t.Fatalf("cli.json after uninstall: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-mesh")); !os.IsNotExist(err) {
		t.Fatalf("plugin dir left behind: %v", err)
	}
}

func TestOpencodeRefusals(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	requireOK(t, os.MkdirAll(dir, 0o755))
	real := filepath.Join(home, "real.json")
	requireOK(t, os.WriteFile(real, []byte(`{"plugins":[]}`), 0o600))
	requireOK(t, os.Symlink(real, filepath.Join(dir, "cli.json")))
	if err := new(installer).opencodeInstall(home, testBin, true); err == nil || !strings.Contains(err.Error(), "refusing to replace non-regular file") {
		t.Fatalf("replaced a symlinked cli.json: %v", err)
	}
	if b, _ := os.ReadFile(real); string(b) != `{"plugins":[]}` {
		t.Fatalf("symlink target changed: %s", b)
	}
	foreign := filepath.Join(dir, "agent-mesh", "tui.js")
	if _, err := os.Lstat(foreign); !os.IsNotExist(err) {
		t.Fatalf("refused cli.json left an installed plugin: %v", err)
	}
	requireOK(t, os.Remove(filepath.Join(dir, "cli.json")))
	writeFixture(t, foreign, "mine", 0o644)
	for _, add := range []bool{true, false} {
		if err := new(installer).opencodeInstall(home, testBin, add); err == nil || !strings.Contains(err.Error(), "is not managed by agent-mesh") {
			t.Fatalf("add=%v touched a foreign plugin: %v", add, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cli.json")); !os.IsNotExist(err) {
		t.Fatalf("cli.json lists a plugin that was refused: %v", err)
	}
	if b, _ := os.ReadFile(foreign); string(b) != "mine" {
		t.Fatalf("foreign plugin changed: %s", b)
	}
}

func TestPiExtensions(t *testing.T) {
	for _, c := range []struct{ name, dir string }{{"pi", ".pi"}, {"omp", ".omp"}} {
		home := t.TempDir()
		path := filepath.Join(home, c.dir, "agent", "extensions", "agent-mesh.ts")
		requireOK(t, new(installer).installExtension(home, testBin, c.name, true))
		if b, _ := os.ReadFile(path); !strings.Contains(string(b), "MESH_INTEGRATION_ID="+c.name+"\n") || !strings.Contains(string(b), strconv.Quote(testBin)) {
			t.Fatalf("%s: unexpected extension", c.name)
		}
		requireOK(t, new(installer).installExtension(home, "", c.name, false))
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: left behind: %v", c.name, err)
		}
		requireOK(t, os.WriteFile(path, []byte("// mine"), 0o644))
		for _, add := range []bool{true, false} {
			if err := new(installer).installExtension(home, testBin, c.name, add); err == nil || !strings.Contains(err.Error(), "is not managed by agent-mesh") {
				t.Fatalf("%s add=%v: touched a foreign file: %v", c.name, add, err)
			}
		}
	}
	home := t.TempDir() // a skill folder linked into the user's dotfiles stays
	link := filepath.Join(home, ".agents", "skills", "agent-mesh")
	requireOK(t, os.MkdirAll(filepath.Dir(link), 0o700))
	requireOK(t, os.Symlink(t.TempDir(), link))
	for _, add := range []bool{true, false} {
		requireOK(t, new(installer).installExtension(home, testBin, "skill", add))
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("uninstall removed a linked skill folder: %v", err)
	}
}

func TestOpencodeUninstallKeepsPluginWhenConfigWriteFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a directory's mode does not stop writes on Windows")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	requireOK(t, new(installer).opencodeInstall(home, testBin, true))
	requireOK(t, os.Chmod(dir, 0o500)) // a read-only directory makes the cli.json write fail
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if new(installer).opencodeInstall(home, "", false) == nil {
		t.Fatal("uninstall succeeded without write access to cli.json")
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-mesh", "tui.js")); err != nil {
		t.Fatalf("plugin removed while cli.json still lists it: %v", err)
	}
}

func TestCheckPath(t *testing.T) {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	if err := checkPath(testBin); err == nil || !strings.Contains(err.Error(), "agm is not on PATH") {
		t.Fatalf("no agm on PATH: %v", err)
	}
	// The same file passes without running it: this one would fail to run.
	same := t.TempDir()
	writeFixture(t, filepath.Join(same, "agm"+exe), "not a program", 0o755)
	t.Setenv("PATH", same)
	requireOK(t, checkPath(filepath.Join(same, "agm"+exe)))
	// Another file passes when it prints this version: a copy of this binary run as agm.
	agmOnPATH(t)
	requireOK(t, checkPath(testBin))
	// An agm of another version is refused, naming both.
	other := t.TempDir()
	if runtime.GOOS == "windows" {
		writeFixture(t, filepath.Join(other, "agm.cmd"), "@echo 0.9\r\n", 0o755) // npm's shims are .cmd files
	} else {
		writeFixture(t, filepath.Join(other, "agm"), "#!/bin/sh\necho 0.9\n", 0o755)
	}
	t.Setenv("PATH", other)
	if err := checkPath(testBin); err == nil || !strings.Contains(err.Error(), "agm on PATH is "+filepath.Join(other, "agm")) ||
		!strings.Contains(err.Error(), `version "0.9"`) || !strings.Contains(err.Error(), testBin) {
		t.Fatalf("another agm on PATH: %v", err)
	}
}

func TestWindowsInstallsOnlyWhatRuns(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the Windows refusals")
	}
	home := socketDir(t)
	setHome(t, home)
	t.Setenv("PATH", filepath.Dir(agmOnPATH(t)))
	test, _ := os.Executable()
	var out strings.Builder
	err := manage([]string{"pi", "codex", "omp", "opencode", "claude"}, true, &out) // no pwsh on this PATH
	if err == nil || !strings.Contains(err.Error(), "pi: not on Windows: pi runs on Node") || !strings.Contains(err.Error(), "codex: not supported on Windows yet") {
		t.Fatalf("refusals: %v", err)
	}
	const noPwsh = ": install PowerShell 7 (pwsh): Windows PowerShell 5.1 drops double quotes from agm's arguments\n"
	if out.String() != "omp: installed\nopencode: installed\nopencode"+noPwsh+"claude: installed\nclaude"+noPwsh {
		t.Fatalf("output: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("a refused harness was touched: %v", err)
	}
	ext := readFixture(t, filepath.Join(home, ".omp", "agent", "extensions", "agent-mesh.ts"))
	if !strings.Contains(ext, strconv.Quote(test)) {
		t.Fatal("the extension does not start this binary")
	}
}
