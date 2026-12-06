package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpencodeListEntry(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	cfg := filepath.Join(dir, "cli.json")
	writeFixture(t, cfg, `{"plugins":["./herdr-opencode"],"theme":"x"}`, 0o640)
	for range 2 {
		requireOK(t, new(installer).opencodeInstall(home, "/opt/agm", true))
	}
	if got := readFixture(t, cfg); strings.Count(got, "./agent-mesh") != 1 || !strings.Contains(got, "./herdr-opencode") || !strings.Contains(got, `"theme": "x"`) {
		t.Fatalf("cli.json after install: %s", got)
	}
	if !strings.Contains(readFixture(t, filepath.Join(dir, "agent-mesh", "tui.js")), "/opt/agm") {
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
	skipHarness(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	requireOK(t, os.MkdirAll(dir, 0o755))
	real := filepath.Join(home, "real.json")
	requireOK(t, os.WriteFile(real, []byte(`{"plugins":[]}`), 0o600))
	requireOK(t, os.Symlink(real, filepath.Join(dir, "cli.json")))
	if err := new(installer).opencodeInstall(home, "/opt/agm", true); err == nil || !strings.Contains(err.Error(), "refusing to replace non-regular file") {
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
		if err := new(installer).opencodeInstall(home, "/opt/agm", add); err == nil || !strings.Contains(err.Error(), "is not managed by agent-mesh") {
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
	skipHarness(t)
	for _, c := range []struct{ name, dir string }{{"pi", ".pi"}, {"omp", ".omp"}} {
		home := t.TempDir()
		path := filepath.Join(home, c.dir, "agent", "extensions", "agent-mesh.ts")
		requireOK(t, new(installer).installExtension(home, "/opt/agm", c.name, true))
		if b, _ := os.ReadFile(path); !strings.Contains(string(b), "MESH_INTEGRATION_ID="+c.name+"\n") || !strings.Contains(string(b), "/opt/agm") {
			t.Fatalf("%s: unexpected extension", c.name)
		}
		requireOK(t, new(installer).installExtension(home, "", c.name, false))
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: left behind: %v", c.name, err)
		}
		requireOK(t, os.WriteFile(path, []byte("// mine"), 0o644))
		for _, add := range []bool{true, false} {
			if err := new(installer).installExtension(home, "/opt/agm", c.name, add); err == nil || !strings.Contains(err.Error(), "is not managed by agent-mesh") {
				t.Fatalf("%s add=%v: touched a foreign file: %v", c.name, add, err)
			}
		}
	}
}

func TestOpencodeUninstallKeepsPluginWhenConfigWriteFails(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	requireOK(t, new(installer).opencodeInstall(home, "/opt/agm", true))
	requireOK(t, os.Chmod(dir, 0o500)) // a read-only directory makes the cli.json write fail
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if new(installer).opencodeInstall(home, "", false) == nil {
		t.Fatal("uninstall succeeded without write access to cli.json")
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-mesh", "tui.js")); err != nil {
		t.Fatalf("plugin removed while cli.json still lists it: %v", err)
	}
}
